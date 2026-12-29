"""The scenarios of scripts/e2e.sh, which starts this file. Standard library only."""

import base64
import contextlib
import hashlib
import hmac
import http.server
import json
import os
import re
import secrets
import shutil
import signal
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from pathlib import Path

CONTEXT = "kind-" + os.environ.get("KIND_CLUSTER", "a2p")
PROJECT, ASIDE = "a2p", "a2p-before-e2e"
DIRECTORIES = ("terraform/platform/capacity", "platform/a2p-groups", "platform/a2p-caches", "platform/a2p-redis", "platform/a2p-postgresql",
               "platform/a2p-mysql", "platform/a2p-rabbitmq", "platform/a2p-kafka", "platform/a2p-attachments", "capacity")
# What holds the requests of agents: Argo CD delivers a merge through one of them.
PARENTS = ("a2p-caches", "a2p-groups", "a2p-redis", "a2p-postgresql", "a2p-mysql", "a2p-rabbitmq", "a2p-kafka", "a2p-attachments", "a2p-placement-local", "a2p-placement-local-b")
# The versions of the capability, the oldest first: a profile declares each of them up to its own.
VERSIONS = ("2026-12-24", "2026-12-25", "2027-01-01")
GROUPS = "groups.groups.gitlab.m.crossplane.io"
SOURCE = "http://gitlab.gitlab.svc/root/a2p.git"
OWNER = "a2p.chussenot.github.io/owner"
TRACKING, APPLIED = "argocd.argoproj.io/tracking-id", "kubectl.kubernetes.io/last-applied-configuration"
# Argo CD can begin to repair a cache while it removes it. The cluster refuses, and it gives up after 5 minutes and some seconds.
RELEASED = 420
# The job that applies: the namespaces that have a state of their own, and those from before, which share one.
APPLY, SHARED = "apply local", "apply terraform/platform"
# The version before the one under test, for `upgrade`: the last without modules (ADR-0018).
FORMER = os.environ.get("A2P_FORMER", "62210f7")
# To see every mistake of a new scenario in one run: a failed check or a wait in vain is said, and the run fails at its end.
GO_ON, FAILED = "A2P_E2E_GO_ON" in os.environ, []
START = time.monotonic()


def say(text):
    minutes, seconds = divmod(int(time.monotonic() - START), 60)
    print(f"{minutes:02}:{seconds:02}  {text}", flush=True)


def check(what, condition, found=""):
    if condition:
        say(f"ok  {what}")
    elif GO_ON:
        FAILED.append(what)
        say(f"FAILED, and goes on: {what}: {found}")
    else:
        raise AssertionError(f"{what}: {found}")


def run(*command, **options):
    done = subprocess.run(command, text=True, capture_output=True, **options)
    if done.returncode:
        raise RuntimeError(f"{' '.join(command[:4])}...: {done.stderr.strip()[-2000:] or done.stdout.strip()[-2000:]}")
    return done.stdout.strip()


def kubectl(*arguments, **options):
    return run("kubectl", "--context", CONTEXT, *arguments, **options)


def sql(query):
    """What a query of one JSON value gives in the database of the run."""
    return json.loads(kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "psql", "-U", "postgres", "-d", "e2e", "-qtAc", query))


def get(kind, name, namespace="default"):
    """The object, or None when it does not exist."""
    text = kubectl("get", kind, name, "-n", namespace, "--ignore-not-found", "-o", "json")
    return json.loads(text) if text else None


def free_ports(n):
    """Held together, so that they are different ones."""
    with contextlib.ExitStack() as held:
        ports = []
        for _ in range(n):
            free = held.enter_context(socket.socket())
            free.bind(("127.0.0.1", 0))
            ports.append(free.getsockname()[1])
        return ports


def until(what, wanted, read, limit=300, pause=2):
    """Reads until wanted(value), and returns it with every different value seen before."""
    seen, end = [], time.monotonic() + limit
    while True:
        value = read()
        if value not in seen:
            seen.append(value)
        if wanted(value):
            return seen
        if time.monotonic() > end:
            check(what, False, f"not after {limit} s, saw {seen}")
            return seen
        time.sleep(pause)


# Neither the session's proxy nor a redirect.
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None


def request(method, url, headers, body=None, context=None):
    """The status and the text of any answer."""
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), NoRedirect, urllib.request.HTTPSHandler(context=context))
    call = urllib.request.Request(url, method=method, headers=headers, data=body)
    try:
        with opener.open(call, timeout=70) as answer:
            return answer.status, answer.read().decode(), answer.headers
    except urllib.error.HTTPError as answer:
        return answer.code, answer.read().decode(), answer.headers


class GitLab:
    """GitLab, for whoever has the token."""

    def __init__(self, url, token):
        self.url, self.token = url, token

    def status(self, method, path, body=None):
        headers = {"PRIVATE-TOKEN": self.token, "Content-Type": "application/json"}
        return request(method, f"{self.url}/api/v4/{path}", headers, json.dumps(body).encode() if body is not None else None)

    def __call__(self, method, path, body=None):
        status, text, _ = self.status(method, path, body)
        if status >= 300:
            raise RuntimeError(f"GitLab: {method} {path}: {status} {text[:500]}")
        return json.loads(text) if text else None


class Relay:
    """In front of GitLab, for the server alone. Changes nothing of what GitLab does, but the connection can break
    at a chosen call, before GitLab gets it or before its answer is passed on."""

    def __init__(self, target, host="127.0.0.1"):
        self.down, self.accidents, self.calls = False, [], 0
        relay = self

        class Pass(http.server.BaseHTTPRequestHandler):
            def do(self):
                relay.calls += 1
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                accident = relay.accident(self.command, self.path, body.decode())
                if accident and accident["when"] == "before":
                    accident["then"]()
                if relay.down or accident and accident["when"] == "before":
                    return
                headers = {k: v for k, v in self.headers.items() if k.lower() not in ("host", "connection", "accept-encoding", "content-length")}
                status, text, answered = request(self.command, target + self.path, headers, body or None)
                if accident:
                    accident["then"]()
                    return
                self.send_response(status)
                for name, value in answered.items():
                    if name.lower() not in ("connection", "transfer-encoding", "content-length", "server", "date"):
                        self.send_header(name, value)
                self.send_header("Content-Length", str(len(text.encode())))
                self.end_headers()
                self.wfile.write(text.encode())

            do_GET = do_POST = do_PUT = do_DELETE = do

            def log_message(self, *_):
                pass

        self.server = http.server.ThreadingHTTPServer((host, 0), Pass)
        self.url = f"http://{host}:{self.server.server_port}"
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def accident(self, method, path, body):
        for accident in self.accidents:
            if method == "POST" and path.endswith(accident["call"]) and accident["about"] in body:
                self.accidents.remove(accident)
                return accident
        return None

    def breaks(self, when, call, about, then=lambda: None):
        """The next POST to call whose body names about loses its connection, once."""
        self.accidents.append({"when": when, "call": call, "about": about, "then": then})


class Owner:
    """What a person does in GitLab: read, merge, close, run again."""

    def __init__(self, api, project):
        self.api, self.path = api, f"projects/{project}"

    def merge(self, number, squash=False):
        """As the owner merges: once GitLab says that it can be."""
        path = f"{self.path}/merge_requests/{number}"

        def state():
            return self.api("GET", path)["detailed_merge_status"]

        # Just after another merge GitLab can refuse although it said "mergeable": look again.
        for _ in range(5):
            until(f"merge request {number} can be merged", lambda s: s == "mergeable", state)
            status, text, _ = self.api.status("PUT", f"{path}/merge", {"squash": squash})
            if status not in (405, 409):
                break
            time.sleep(2)
        if status != 200:
            raise RuntimeError(f"merge request {number} is not merged: {status} {text}")
        say(f"    the owner merged merge request {number}")

    def correct(self, path, old, new):
        """The owner changes a file on main."""
        file = f"{self.path}/repository/files/{urllib.parse.quote(path, safe='')}"
        content = self.api.status("GET", f"{file}/raw?ref=main")[1]
        assert content.count(old) == 1, content
        self.api("PUT", file, {"branch": "main", "content": content.replace(old, new), "commit_message": "fix: by hand"})
        say(f"    the owner corrected {path} on main")

    def close(self, number):
        self.api("PUT", f"{self.path}/merge_requests/{number}", {"state_event": "close"})
        say(f"    the owner closed merge request {number}")

    def wait_for_main(self, pushed=False):
        """Until no pipeline of main is at work. Returns the status of the last one.

        pushed: main was just pushed, and its pipeline may not exist yet.
        """
        def last():
            pipelines = self.api("GET", f"{self.path}/pipelines?ref=main&per_page=20")
            if pushed and not pipelines:
                return "not created"
            busy = [p for p in pipelines if p["status"] not in ("success", "failed", "canceled", "skipped", "manual")]
            return (busy or pipelines or [{"status": "none"}])[0]["status"]
        return until("the pipelines of main end", lambda s: s in ("success", "failed", "canceled", "skipped", "manual", "none"), last, 600)[-1]

    def applies(self, name=APPLY):
        """The jobs of the last pipelines of main that apply, the newest first."""
        return [j for p in self.api("GET", f"{self.path}/pipelines?ref=main&per_page=8") for j in self.api("GET", f"{self.path}/pipelines/{p['id']}/jobs") if j["name"] == name]

    def apply_again(self, name=APPLY):
        """Runs the last apply job of main again, or a new pipeline when it had succeeded."""
        job = self.applies(name)[0]
        if job["status"] == "success":
            self.api("POST", f"{self.path}/pipeline", {"ref": "main"})
        else:
            self.api("POST", f"{self.path}/jobs/{job['id']}/retry")
        say("    the owner ran the apply again")

    @contextlib.contextmanager
    def paused(self):
        """While it lasts, no runner takes a job that applies."""
        runner = f"runners/{self.api('GET', f'{self.path}/runners?tag_list=terraform-apply')[0]['id']}"
        self.api("PUT", runner, {"paused": True})
        try:
            yield
        finally:
            self.api("PUT", runner, {"paused": False})

    def canceled(self, number, name=APPLY):
        """Merges, and cancels the apply before a runner takes it: one that is stopped halfway leaves Terraform's state locked."""
        self.wait_for_main()
        last = max((j["id"] for j in self.applies(name)), default=0)
        with self.paused():
            self.merge(number)
            waiting = until("the apply waits for a runner", bool, lambda: [j for j in self.applies(name) if j["id"] > last and j["status"] == "pending"], 120)[-1]
            self.api("POST", f"{self.path}/jobs/{waiting[0]['id']}/cancel")
        say("    the owner canceled the apply")

    def ended(self, job):
        """The job, once it has ended."""
        return until(f"job {job['id']} ends", lambda j: j["status"] in ("success", "failed", "canceled"), lambda: self.api("GET", f"{self.path}/jobs/{job['id']}"), 600)[-1]

    def said(self, job, uid=None):
        """The log of a job, or what it published of a Capacity."""
        status, text, _ = self.api.status("GET", f"{self.path}/jobs/{job['id']}/{f'artifacts/evidence/{uid}.json' if uid else 'trace'}")
        if status != 200:
            raise AssertionError(f"job {job['id']}, {uid or 'its log'}: {status}")
        return json.loads(text) if uid else text

    def scheduled(self):
        """The pipeline of each night, now. Returns its jobs by their names, once they have ended."""
        path = f"{self.path}/pipelines?source=schedule&per_page=1"
        before = [p["id"] for p in self.api("GET", path)]
        self.api("POST", f"{self.path}/pipeline_schedules/{self.api('GET', f'{self.path}/pipeline_schedules')[0]['id']}/play")
        new = until("the schedule has a pipeline", lambda ids: ids and ids != before, lambda: [p["id"] for p in self.api("GET", path)], 120)[-1][0]
        return {j["name"]: self.ended(j) for j in self.api("GET", f"{self.path}/pipelines/{new}/jobs")}


@contextlib.contextmanager
def refusing(resource, operation, expression):
    """While it lasts, a rule of the cluster refuses the objects for which expression is true."""
    group, _, plural = resource.rpartition("/")
    probe = f"object.metadata.name == 'a2p-e2e-probe' || ({expression})"
    rules = [{"apiGroups": [""], "apiVersions": ["v1"], "operations": ["CREATE"], "resources": ["configmaps"]},
             {"apiGroups": [group], "apiVersions": ["*"], "operations": [operation], "resources": [plural]}]
    kubectl("apply", "-f", "-", input=json.dumps({"apiVersion": "v1", "kind": "List", "items": [
        {"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicy", "metadata": {"name": "a2p-e2e"},
         "spec": {"failurePolicy": "Fail", "matchConstraints": {"resourceRules": rules},
                  "validations": [{"expression": f"!({probe})", "message": "refused by the end-to-end test"}]}},
        {"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicyBinding", "metadata": {"name": "a2p-e2e"},
         "spec": {"policyName": "a2p-e2e", "validationActions": ["Deny"]}}]}))
    try:
        until("the rule of the cluster works", bool, lambda: "refused by the end-to-end test" in subprocess.run(
            ["kubectl", "--context", CONTEXT, "create", "configmap", "a2p-e2e-probe", "--dry-run=server"],
            capture_output=True, text=True).stderr, 60)
        yield
    finally:
        kubectl("delete", "validatingadmissionpolicybinding,validatingadmissionpolicy", "a2p-e2e", "--ignore-not-found")


@contextlib.contextmanager
def waiting(operation, namespace):
    """While it lasts, the cluster asks this process about the quota of the namespace, and gets no answer for 30 seconds. Gives what waits for the first question."""
    host = run("docker", "exec", f"{CONTEXT.removeprefix('kind-')}-control-plane", "ip", "route", "show", "default").split()[2]
    with socket.create_server(("0.0.0.0", 0)) as nobody:
        nobody.settimeout(300)
        kubectl("apply", "-f", "-", input=json.dumps({
            "apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingWebhookConfiguration", "metadata": {"name": "a2p-e2e"},
            "webhooks": [{"name": "waiting.a2p.e2e", "admissionReviewVersions": ["v1"], "sideEffects": "None", "failurePolicy": "Fail", "timeoutSeconds": 30,
                          "clientConfig": {"url": f"https://{host}:{nobody.getsockname()[1]}/"},
                          "namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": namespace}},
                          "rules": [{"apiGroups": [""], "apiVersions": ["v1"], "operations": [operation], "resources": ["resourcequotas"]}]}]}))
        asked = []  # a connection that is not kept is closed
        try:
            yield lambda: asked.append(nobody.accept())
        finally:
            kubectl("delete", "validatingwebhookconfiguration", "a2p-e2e", "--ignore-not-found")


def killed(job):
    """The pod of a job is gone at once, as with its node."""
    [pod] = [p["metadata"]["name"] for p in json.loads(kubectl("get", "pods", "-n", "gitlab-runner", "-o", "json"))["items"]
             if p["metadata"].get("annotations", {}).get("job.runner.gitlab.com/id") == str(job["id"])]
    kubectl("delete", "pod", pod, "-n", "gitlab-runner", "--grace-period=0", "--force")
    say(f"    the pod of job {job['id']} was killed")


def aged(uid):
    """The lock that a killed job left is of two hours ago: nobody waits for so long here, and it is all that a job looks at."""
    lease = get("lease", f"lock-tfstate-default-{uid}-state", "terraform")
    name = "app.terraform.io/lock-info"
    lock = json.loads(lease["metadata"]["annotations"][name])
    check("the killed job left its lock", lock["ID"] and lease["spec"].get("holderIdentity"), lease)
    lock["Created"] = f"{datetime.now(timezone.utc) - timedelta(hours=2):%Y-%m-%dT%H:%M:%SZ}"
    kubectl("annotate", "--overwrite", "lease", lease["metadata"]["name"], "-n", "terraform", f"{name}={json.dumps(lock)}")


def existing(api):
    """Every Capacity there is: on GitLab's main, in the commit under test and in the cluster."""
    found = []
    for directory in DIRECTORIES:
        status, text, _ = api.status("GET", f"projects/root%2F{PROJECT}/repository/tree?ref=main&recursive=true&per_page=100&path={directory}")
        if status == 200:
            found += [f"GitLab: {f['path']}" for f in json.loads(text) if f["name"].endswith(".json")]
    found += [f"HEAD: {f}" for f in run("git", "ls-tree", "-r", "--name-only", "HEAD", *(d + "/" for d in DIRECTORIES)).splitlines() if f.endswith(".json")]
    kinds = f"namespaces,applications.argoproj.io,{GROUPS}"
    for name in kubectl("get", kinds, "-A", "-o", "name").splitlines():
        if re.search(r"/a2p-(ns|cache|group|redis|pg|mysql|rmq|kafka|att|os|acc)-", name):
            found.append(f"the cluster: {name}")
    return found


def delivered(commit):
    """Until the servers in the cluster are those of a commit of `pipelines`."""
    kubectl("annotate", "application", "a2p-server", "-n", "argocd", "--overwrite", "argocd.argoproj.io/refresh=normal")
    until("Argo CD delivered a2p", lambda s: s == (commit, "Synced", "Healthy"),
          lambda: (lambda s: (s["sync"].get("revision"), s["sync"]["status"], s["health"]["status"]))(get("application", "a2p-server", "argocd")["status"]), 420, 3)
    kubectl("rollout", "status", "deployment/a2p-server", "-n", "a2p", "--timeout=5m")
    # A former one that still ends keeps its connections, and the role has 50 for all: 10 for each server, with those of the run.
    until("no former server is left", lambda ends: not ends,
          lambda: kubectl("get", "pods", "-n", "a2p", "-l", "app=a2p-server", "-o", "jsonpath={.items[*].metadata.deletionTimestamp}"), 120)


def argo(name):
    """What Argo CD says of an Application: revision, health, errors."""
    status = get("application", name, "argocd")["status"]
    return status["sync"].get("revision"), status["health"]["status"], [c["message"] for c in status.get("conditions", [])]


def rename(api, old, new):
    api("PUT", f"projects/root%2F{old}", {"path": new, "name": new})


class Stage:
    """The project of the run, the server, its agents, and the way back."""

    def __init__(self):
        self.api = administrator()
        self.dir = Path(tempfile.mkdtemp(prefix="a2p-e2e-"))
        self.log = self.dir / "server.log"
        self.server = self.profiles = None
        self.renamed, self.binary, self.tool = False, "dist/a2p", "dist/a2p"  # what serves, and what the administrator has
        self.keys, self.kills = [], 0  # kills: those that a call was waiting for
        self.heard = threading.local()  # the headers of the latest answer, for the thread that asked
        self.database = Path(os.environ.get("XDG_CONFIG_HOME", Path.home() / ".config")) / "a2p/database/e2e"

    def __enter__(self):
        if self.api.status("GET", f"projects/root%2F{ASIDE}")[0] == 200:
            say("a run was interrupted: putting the first project back")
            self.renamed = True
            self.put_back()
        if self.database.exists():
            say("a run was interrupted: removing its database")
            run("scripts/database.sh", "drop", "e2e")
        if found := existing(self.api):
            raise SystemExit("e2e: a Capacity exists, and this run could destroy it:\n  " + "\n  ".join(found))
        first = self.api("GET", f"projects/root%2F{PROJECT}")
        Owner(self.api, first["id"]).wait_for_main()
        rename(self.api, PROJECT, ASIDE)
        self.renamed = True
        try:
            self.prepare()
        except BaseException:
            self.__exit__(*sys.exc_info())
            raise
        return self

    def prepare(self):
        # The commit under test is the main of the new project.
        run("scripts/gitlab.sh", "push", env=os.environ | {"GITLAB_MAIN": "HEAD"})
        self.project = self.api("GET", f"projects/root%2F{PROJECT}")
        self.owner = Owner(self.api, self.project["id"])
        say(f"project root/{PROJECT} is now {self.project['id']}, main at {run('git', 'rev-parse', '--short', 'HEAD')}; the first one is aside")
        run("scripts/gitlab.sh", "argocd")
        check("main of the new project is applied", self.owner.wait_for_main(pushed=True) == "success")
        self.followed()
        delivered(self.api("GET", f"projects/{self.project['id']}/repository/branches/pipelines")["commit"]["id"])
        self.configure()
        self.start()

    def configure(self):
        run("scripts/a2p.sh", "setup", env=os.environ | {"A2P_SERVE_DIR": str(self.dir), "A2P_DATABASE": "e2e"})
        self.config = json.loads((self.dir / "config.json").read_text())
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(self.dir / "tls.crt", self.dir / "tls.key")
        # A profile declares the first version, or every version up to the one its address ends with.
        profiles = {version: json.dumps({"ucp": {
            "version": "2026-08-25", "services": {}, "payment_handlers": {},
            "capabilities": {"io.github.chussenot.platform.capacity": [{
                "version": declared,
                "spec": "https://chussenot.github.io/a2p/reference/capacity-api/",
                "schema": f"https://chussenot.github.io/a2p/ucp/{declared}/capacity.json"} for declared in VERSIONS[:number + 1]]}}}).encode()
            for number, version in enumerate(VERSIONS)}

        class Profile(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                profile = profiles[next((v for v in VERSIONS if self.path.endswith(f"-{v}.json")), VERSIONS[0])]
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(profile)))
                self.end_headers()
                self.wfile.write(profile)

            def log_message(self, *_):
                pass

        self.profiles = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Profile)
        self.profiles.socket = context.wrap_socket(self.profiles.socket, server_side=True)
        threading.Thread(target=self.profiles.serve_forever, daemon=True).start()
        self.profiles_at = f"127.0.0.1:{self.profiles.server_port}"
        port, metrics = free_ports(2)
        self.url = f"https://127.0.0.1:{port}"
        self.trust = ssl.create_default_context(cafile=str(self.dir / "tls.crt"))
        self.config |= {"listen": f"127.0.0.1:{port}", "metrics_listen": f"127.0.0.1:{metrics}", "public_url": self.url}
        (self.dir / "config.json").write_text(json.dumps(self.config))
        # `setup` made alice. A token that was replaced stays in `former`, to be looked for.
        self.tokens, self.former = {"alice": (self.dir / "alice.token").read_text().strip()}, []
        self.declared, self.answers = {}, []  # the version of an agent's profile when it is not the first; every answer, as it came
        self.a2p("update", "alice", "--profile", self.profile("alice"), "--policy", self.policy())
        self.tokens["bob"] = self.a2p("create", "--name", "bob", "--owner", "e2e", "--profile", self.profile("bob"), "--policy", self.policy())

    def policy(self, **changes):
        """A file with a policy: every kind, within limits, unless told otherwise."""
        path = self.dir / f"policy-{secrets.token_hex(4)}.json"
        path.write_text(json.dumps({"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}, "gitlab-group": {}, "cache": {}}} | changes))
        return str(path)

    def a2p(self, *arguments, database="admin.url", code=0, command="agent"):
        """An act of the administrator. Returns the output, or the error when it must fail."""
        done = subprocess.run([self.tool, command, *arguments, "--database", str(self.database / database)], text=True, capture_output=True)
        if done.returncode != code:
            raise AssertionError(f"a2p {command} {" ".join(arguments)}: exit {done.returncode}: {done.stderr}")
        return (done.stderr if code else done.stdout).strip()

    def profile(self, agent):
        return f"https://{self.profiles_at}/{agent}{'-' + self.declared[agent] if agent in self.declared else ''}.json"

    def declares(self, agent, version, **policy):
        """The agent has a profile of this version from now on, at an address of its own: the server keeps what it read at one. And this policy."""
        self.declared[agent] = version
        if version == VERSIONS[0]:
            del self.declared[agent]  # the address it had at first
        self.a2p("update", agent, "--profile", self.profile(agent), "--policy", self.policy(**policy))

    def start(self, status=200):
        """Until /readyz has this status: 503 when one of the systems is away."""
        with self.log.open("a") as log:
            self.server = subprocess.Popen(
                [self.binary, "serve", "--config", str(self.dir / "config.json")], stderr=log,
                env=os.environ | {"SSL_CERT_FILE": str(self.dir / "tls.crt")})

        def ready():
            try:
                return request("GET", f"{self.url}/readyz", {}, context=self.trust)[0]
            except OSError:
                return self.server.poll()
        until(f"the server serves, and /readyz says {status}", lambda s: s == status, ready, 30, 0.2)

    @contextlib.contextmanager
    def second(self):
        """Another server on the same database. Gives its address."""
        port, metrics = free_ports(2)
        (self.dir / "second.json").write_text(json.dumps(self.config | {"listen": f"127.0.0.1:{port}", "metrics_listen": f"127.0.0.1:{metrics}"}))
        url = f"https://127.0.0.1:{port}"
        with self.log.open("a") as log:
            other = subprocess.Popen(["dist/a2p", "serve", "--config", str(self.dir / "second.json")], stderr=log,
                                     env=os.environ | {"SSL_CERT_FILE": str(self.dir / "tls.crt")})

        def ready():
            try:
                return request("GET", f"{url}/readyz", {}, context=self.trust)[0]
            except OSError:
                return other.poll()
        try:
            until("the second server is ready", lambda s: s == 200, ready, 30, 0.2)
            yield url
        finally:
            other.send_signal(signal.SIGTERM)
            check("the second server stops with 0", other.wait(60) == 0)

    def restart(self, status=200, **changes):
        """The server again, with another configuration."""
        self.stop()
        for name, change in changes.items():
            self.config[name] = self.config[name] | change
        (self.dir / "config.json").write_text(json.dumps(self.config))
        self.start(status)

    def api_answers(self):
        try:
            return self.api.status("GET", "version")[0] == 200
        except OSError:
            return False

    def gitlab_answers(self):
        until("GitLab answers", bool, self.api_answers, 900, 5)

    def stop(self):
        self.server.send_signal(signal.SIGTERM)
        code, self.server = self.server.wait(60), None
        return code

    def call(self, agent, method, path, body=None, key=None, url=None):
        """An operation. Returns its status, its answer and the raw text."""
        headers = {"Authorization": f"Bearer {self.tokens[agent]}", "UCP-Agent": f'profile="{self.profile(agent)}"'}
        if body is not None:
            headers["Content-Type"] = "application/json"
        if method != "GET":
            headers["Idempotency-Key"] = key or secrets.token_hex(16)
            self.keys.append(headers["Idempotency-Key"])
        status, text, self.heard.headers = request(method, f"{url or self.url}/v1{path}", headers, json.dumps(body).encode() if body is not None else None, self.trust)
        self.answers.append(text)
        return status, json.loads(text), text

    def submit(self, agent, method, path, body=None):
        """A write that must be accepted. Returns the number of its merge request."""
        status, answer, text = self.call(agent, method, path, body)
        check(f"{agent}: {method} {path} is accepted for review", status == 202, text)
        return answer["receipt"]["change"]["number"]

    def outcome(self, agent, method, path, body=None, key=None):
        status, answer, _ = self.call(agent, method, path, body, key)
        return answer["code"] if status != 200 else answer.get("messages", [{"code": "success"}])[0]["code"]

    def capacity(self, identity, agent="alice"):
        status, answer, text = self.call(agent, "GET", f"/capacities/{identity}")
        if status != 200 or "capacity" not in answer:
            raise AssertionError(f"{identity}: {status} {text}")
        return answer["capacity"]

    def phase(self, identity):
        c = self.capacity(identity)
        return f"{c['phase']} ({c['reason']})"

    def reaches(self, identity, phase, limit=None, agent="alice"):
        """Follows a Capacity to a phase that was observed since. Returns the phases before it."""
        limit = limit or (RELEASED if phase == "released" else 300)
        asked = datetime.now(timezone.utc)

        def seen_now():
            c = self.capacity(identity, agent)
            old = c["phase"] != "released" and datetime.fromisoformat(c["observed_at"]) < asked
            return f"{c['phase']} ({c['reason']})" + (", as of before" if old else "")
        seen = until(f"{identity} is {phase}", lambda p: p == phase or p.split(" ")[0] == phase and "before" not in p, seen_now, limit)
        say(f"ok  {identity}: {' -> '.join(seen)}")
        return seen[:-1]

    def executed(self, identity, *wanted, agent="alice"):
        """The records name the executions of its last request: one in each event that concluded it, and the last one in the request."""
        def show():
            shown = [json.loads(line) for line in self.a2p("show", identity, "--json", command="capacity").splitlines()][-1]
            return shown, shown["requests"][-1]
        # Everything can be there before the job has ended. The event does not have its end then.
        shown, last = until(f"{identity}: the end of its execution is known", lambda s: "run_began_at" not in s[1] or "run_ended_at" in s[1], show, 90)[-1]

        def run_of(record):
            return {k: v for k, v in record.items() if k.startswith("run_")}
        concluded = [(e["type"], run_of(e["data"])) for e in shown["events"] if e.get("request_id") == last["id"] and e["type"] in ("request.failed", "request.succeeded")]
        check(f"{identity}: its last request was concluded as {', '.join(wanted)}", [t.removeprefix("request.") for t, _ in concluded] == list(wanted), concluded)
        check("the request has the execution of its last event", concluded[-1][1].items() <= run_of(last).items(), (last, concluded))
        for _, ran in concluded:
            behind = self.api("GET", f"projects/{self.project['id']}/repository/merge_base?refs[]={ran['run_revision']}&refs[]={last['merged_sha']}")
            check(f"execution {ran['run_id']} worked on a commit that has the request's", behind["id"] == last["merged_sha"], (ran, last))
        answer = self.call(agent, "GET", f"/capacities/{identity}/history")[2]
        check("agents do not read it", "run_" not in answer, answer)
        return shown, [ran for _, ran in concluded[:-1]] + [run_of(last)]

    def writes(self):
        """How many branches and merge requests GitLab has."""
        path = f"projects/{self.project['id']}"
        return (len(self.api("GET", f"{path}/repository/branches?per_page=100&search=a2p/")),
                len(self.api("GET", f"{path}/merge_requests?state=all&per_page=100")))

    def diff(self, number):
        """The files that a merge request changes. GitLab computes them after it has made the merge request: none is not ready."""
        path = f"projects/{self.project['id']}/merge_requests/{number}/diffs"
        return until(f"merge request {number} has its diff", bool, lambda: self.api("GET", path), 60)[-1]

    def main(self):
        """The commit GitLab's main is at."""
        return self.api("GET", f"projects/{self.project['id']}/repository/branches/main")["commit"]["id"]

    def followed(self):
        """Until Argo CD has compared the cluster with GitLab's main."""
        # Those that main has: the project that was aside can be older than the commit under test, and Argo CD makes or removes the difference.
        there = {f["name"] for f in self.api("GET", f"projects/{self.project['id']}/repository/tree?ref=main&per_page=100&path=platform/apps")}
        parents = [name for name in PARENTS if f"{name}.yaml" in there]
        until("Argo CD reads GitLab's main", lambda seen: seen == {self.main()},
              lambda: {get("application", name, "argocd") and argo(name)[0] for name in parents}, 120)

    def commit(self, message, wanted, branch="main"):
        """What a branch has at these paths from now on; None: nothing."""
        project = f"projects/{self.project['id']}/repository"
        there = {path: self.api.status("GET", f"{project}/files/{urllib.parse.quote(path, safe='')}?ref={branch}")[0] == 200 for path in wanted}
        actions = [{"action": "delete" if content is None else "update" if there[path] else "create", "file_path": path} | ({} if content is None else {"content": content})
                   for path, content in wanted.items() if content is not None or there[path]]
        if actions:
            self.api("POST", f"{project}/commits", {"branch": branch, "commit_message": message, "actions": actions})
            say(f"    the owner committed to {branch}: {message}")

    def retire(self, project):
        """The project of the run ends: nobody has a token for it, and its name is free."""
        for account in self.api("GET", f"projects/{project}/service_accounts"):
            for token in self.api("GET", f"personal_access_tokens?state=active&user_id={account['id']}"):
                self.api("DELETE", f"personal_access_tokens/{token['id']}")
            # A GitLab without a licence has 100 of them at most.
            self.api("DELETE", f"projects/{project}/service_accounts/{account['id']}")
        for token in self.api("GET", f"projects/{project}/deploy_tokens"):
            self.api("DELETE", f"projects/{project}/deploy_tokens/{token['id']}")
        # Last: the next run cleans up only what still has this name.
        name = f"a2p-e2e-{datetime.now(timezone.utc):%Y%m%d-%H%M%S}"
        rename(self.api, PROJECT, name)
        say(f"the project of the run is root/{name}, its tokens are revoked")

    def put_back(self):
        """The first project is root/a2p again, and its main is what is provisioned."""
        if self.api.status("GET", f"projects/root%2F{PROJECT}")[0] == 200:
            project = self.api("GET", f"projects/root%2F{PROJECT}")
            Owner(self.api, project["id"]).wait_for_main()
            self.retire(project["id"])
        rename(self.api, ASIDE, PROJECT)
        first = self.project = self.api("GET", f"projects/root%2F{PROJECT}")
        run("scripts/gitlab.sh", "project")
        run("scripts/gitlab.sh", "argocd")
        self.followed()
        if "a2p-server.yaml" in {f["name"] for f in self.api("GET", f"projects/{first['id']}/repository/tree?ref=main&per_page=100&path=platform/apps")}:
            # Its servers have their database and their tokens again. A database is named in a Secret, which they read once.
            kubectl("delete", "configmap", "-n", "a2p", "-l", "a2p-e2e=true")
            run("scripts/a2p.sh", "cluster")
            delivered(self.api("GET", f"projects/{first['id']}/repository/branches/pipelines")["commit"]["id"])
            kubectl("scale", "deployment", "a2p-server", "-n", "a2p", "--replicas=2")
            kubectl("rollout", "restart", "deployment/a2p-server", "-n", "a2p")
            kubectl("rollout", "status", "deployment/a2p-server", "-n", "a2p", "--timeout=5m")
        # What the run left there goes with its files.
        def left():
            names = [n for n in kubectl("get", f"applications.argoproj.io,{GROUPS}", "-A", "-o", "name").splitlines()
                     if re.search(r"/a2p-(cache|group|redis|pg|mysql|rmq|kafka|att|os|acc)-", n)]
            # After a failure a service and its attachments go at once, and the job that drops a user has no service any
            # more: Argo CD waits for it without end. The Secret and the Roles are gone by then.
            for name in names:
                if "/a2p-att-" in name and "DeletionError" in kubectl("get", name, "-n", "argocd", "--ignore-not-found", "-o", "jsonpath={.status.conditions[*].type}"):
                    kubectl("patch", name, "-n", "argocd", "--type=merge", "-p", '{"metadata":{"finalizers":null}}')
            return names

        # Longer than the retries of an attachment that failed.
        until("Argo CD has removed what the run requested", lambda names: not names, left, 420)
        # A namespace with a state of its own outlives its file: a job removes only what main had, and this main had none.
        for one in kubectl("get", "namespaces", "-o", "name").split():
            if one.startswith("namespace/a2p-ns-e2e-"):
                made = json.loads(kubectl("get", one, "-o", "json"))["metadata"].get("annotations", {}).get("a2p.chussenot.github.io/uid")
                if made:
                    kubectl("delete", one, "--timeout=120s")
                    kubectl("delete", "secret", f"tfstate-default-{made}-state", "-n", "terraform", "--ignore-not-found")
        self.api("POST", f"projects/{first['id']}/pipeline", {"ref": "main"})
        status = Owner(self.api, first["id"]).wait_for_main()
        self.renamed = False
        check(f"root/{PROJECT} is project {first['id']} again, and its main is applied", status == "success", status)

    def __exit__(self, kind, error, _):
        if self.server:
            self.stop()
        if kind:
            say(f"FAILED: {error}")
            if self.log.exists():
                print("".join(self.log.read_text().splitlines(keepends=True)[-15:]), file=sys.stderr)
        if self.profiles:
            self.profiles.shutdown()
        if self.renamed:
            self.put_back()
        if self.database.exists():
            run("scripts/database.sh", "drop", "e2e")
        shutil.rmtree(self.dir)


def discovery(stage):
    """UCP's official tests, and what stands around the API."""
    # The schemas are not published before GitHub Pages is enabled: that rule is not verified.
    entry = {"ucp_version": "2026-08-25", "required_capabilities": ["io.github.chussenot.platform.capacity"],
             "allow_unreachable_urls": ["https://chussenot.github.io/a2p/"]}
    (stage.dir / "input.json").write_text(json.dumps(entry))
    (stage.dir / "fixtures.json").write_text("{}")
    bundle = Path(os.environ.get("SSL_CERT_FILE") or ssl.get_default_verify_paths().cafile or "/etc/ssl/certs/ca-certificates.crt")
    (stage.dir / "bundle.crt").write_bytes(bundle.read_bytes() + (stage.dir / "tls.crt").read_bytes())
    report = run("uvx", "--quiet", "--from", os.environ["CONFORMANCE"], "ucp-conformance", f"--server_url={stage.url}",
                 "--simulation_secret=none", f"--conformance_input={stage.dir}/input.json", f"--fixture_config={stage.dir}/fixtures.json",
                 "--suite=core", env=os.environ | {"SSL_CERT_FILE": f"{stage.dir}/bundle.crt", "NO_PROXY": "127.0.0.1", "no_proxy": "127.0.0.1"})
    summary = " ".join(re.findall(r"(?:Passed|Skipped|Failures|Errors): \d+", report))
    check(f"official UCP conformance tests, suite core: {summary}", summary == "Passed: 3 Skipped: 0 Failures: 0 Errors: 0", report)

    old = ssl.create_default_context(cafile=str(stage.dir / "tls.crt"))
    old.maximum_version = ssl.TLSVersion.TLSv1_2
    try:
        request("GET", f"{stage.url}/healthz", {}, context=old)
        refused = False
    except OSError:
        refused = True
    check("TLS 1.2 is refused", refused)
    status, _, headers = request("GET", f"{stage.url}/v1/capacities", {}, context=stage.trust)
    check("a request without a token is refused with 401", status == 401 and headers["WWW-Authenticate"] == "Bearer", status)
    _, answer, text = stage.call("alice", "GET", "/kinds")
    check("the kinds are listed with the limits of the agent",
          next(p for k in answer["kinds"] if k["kind"] == "namespace" for p in k["parameters"] if p["name"] == "cpu_millicores")["maximum"] == 1000, text)


def limits_of_the_server(stage, number):
    """What GitLab and Kubernetes refuse the server's own credentials. number: an open merge request."""
    gitlab = GitLab(stage.api.url, (stage.dir / "gitlab-token").read_text().strip())
    path = f"projects/{stage.project['id']}"
    branch = stage.api("GET", f"{path}/merge_requests/{number}")["source_branch"]
    for what, method, end, body in [
        ("merge", "PUT", f"merge_requests/{number}/merge", {}),
        ("approve", "POST", f"merge_requests/{number}/approve", {}),
        ("update", "PUT", f"merge_requests/{number}", {"title": "x"}),
        ("close", "PUT", f"merge_requests/{number}", {"state_event": "close"}),
        ("rebase", "PUT", f"merge_requests/{number}/rebase", {}),
        ("delete a branch", "DELETE", f"repository/branches/{urllib.parse.quote(branch, safe='')}", None),
        *((f"commit to {name}", "POST", "repository/commits", {"branch": name, "commit_message": "x", "actions": [
            {"action": "create", "file_path": "x", "content": "x"}]}) for name in ("main", "pipelines")),
        ("delete the branch of the pipeline", "DELETE", "repository/branches/pipelines", None),
        ("run a pipeline", "POST", "pipeline", {"ref": "main"}),
    ]:
        status = gitlab.status(method, f"{path}/{end}", body)[0]
        check(f"GitLab refuses the server: {what}, {status}", status == 403, status)
    check("the server cannot read another project", gitlab.status("GET", f"projects/root%2F{ASIDE}")[0] == 404)

    trust = ssl.create_default_context(cafile=str(stage.dir / "kubernetes-ca.crt"))
    token = (stage.dir / "kubernetes-token").read_text().strip()
    for what, method, path, body in [
        ("create a namespace", "POST", "/api/v1/namespaces", {"metadata": {"name": "a2p-forbidden"}}),
        ("change a namespace", "PATCH", "/api/v1/namespaces/default", {"metadata": {"labels": {"x": "x"}}}),
        ("delete a namespace", "DELETE", "/api/v1/namespaces/a2p-forbidden", None),
        ("read a Secret", "GET", "/api/v1/namespaces/terraform/secrets/tfstate-default-platform", None),
        ("list Secrets", "GET", "/api/v1/secrets", None),
        ("list namespaces", "GET", "/api/v1/namespaces", None),
        ("synchronise an Application", "PATCH", "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p", {"operation": {"sync": {}}}),
        ("read a group written by hand", "GET", "/apis/groups.gitlab.m.crossplane.io/v1alpha1/namespaces/gitlab-groups/groups/platform", None),
    ]:
        kind = "application/merge-patch+json" if method == "PATCH" else "application/json"
        status = request(method, stage.config["kubernetes"]["url"] + path, {"Authorization": f"Bearer {token}", "Content-Type": kind},
                         json.dumps(body).encode() if body else None, trust)[0]
        check(f"Kubernetes refuses the server: {what}, {status}", status == 403, status)


def no_secret_in_the_log(stage):
    log = stage.log.read_text()
    found = [s for s in [*stage.tokens.values(), *stage.former, *stage.keys, *((stage.dir / f).read_text().strip() for f in ("gitlab-token", "kubernetes-token"))] if s in log]
    lines = [json.loads(line) for line in log.splitlines()]
    # A delivery in the background has a line too, and a server that was killed did not write the one of its call.
    writes = [line for line in lines if line["msg"] == "write" and line["outcome"] not in ("completed", "agent_inactive")]
    check(f"the log has {len(lines)} lines, {len(writes)} of them the audit trail, and no token or key", not found and len(writes) + stage.kills == len(stage.keys), (len(writes), stage.kills, len(stage.keys)))


def namespace(name, cpu=500, memory=512, pods=5):
    return {"kind": "namespace", "name": name, "parameters": {"cpu_millicores": cpu, "memory_mib": memory, "pods": pods}}


def terraform(stage):
    """A namespace, with the state that all of them shared before, and with one of its own: the same for its agent."""
    offered, old = stage.config["offerings"], "namespace.e2e-o"
    say("--- without an offering: one state for all")
    stage.config["offerings"] = []
    stage.restart()
    life(stage, 1, "terraform/platform/capacity/e2e-a.json", SHARED)
    stage.owner.merge(stage.submit("alice", "POST", "/capacities", namespace("e2e-o")))
    stage.reaches(old, "ready")

    say("--- offered: a state for each")
    stage.config["offerings"] = offered
    stage.restart()
    life(stage, 2, "capacity/terraform/local/namespace/e2e-a.json", APPLY)
    states(stage)

    say("--- one from before, beside all this")
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{old}", {"parameters": namespace("e2e-o", pods=6)["parameters"]}))
    stage.reaches(old, "ready")
    check("it is changed", quota_of("e2e-o")["pods"] == "6", quota_of("e2e-o"))
    stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{old}/release"))
    stage.reaches(old, "released")
    check("its namespace is gone", get("namespace", "a2p-ns-e2e-o") is None)


def quota_of(name):
    return get("resourcequota", "capacity", f"a2p-ns-{name}")["spec"]["hard"]


def life(stage, format, file, job):
    """From the request to the removal. job: what applies this format."""
    body = namespace

    a, b, c = "namespace.e2e-a", "namespace.e2e-b", "namespace.e2e-c"

    say("--- policy")
    before = stage.writes()
    check("above the agent's limit", stage.outcome("alice", "POST", "/capacities", body("e2e-a", cpu=2000)) == "limit_exceeded")
    check("out of the range", stage.outcome("alice", "POST", "/capacities", body("e2e-a", memory=64)) == "invalid_parameters")
    check("a kind that the policy does not name", stage.outcome("alice", "POST", "/capacities", body("e2e-a") | {"kind": "other"}) == "forbidden")
    check("a name that is a path", stage.outcome("alice", "POST", "/capacities", body("../../x")) == "invalid_parameters")
    check("nothing was written", stage.writes() == before)

    say("--- request")
    key = secrets.token_hex(16)
    status, answer, first = stage.call("alice", "POST", "/capacities", body("e2e-a"), key)
    check("alice requests a namespace: 202 and a receipt", status == 202, first)
    number = answer["receipt"]["change"]["number"]
    say(f"    {first.strip()}")
    one = (before[0] + 1, before[1] + 1)
    until("one branch and one merge request", lambda w: w == one, stage.writes, 120)  # GitLab lists a branch late, once after 29 s
    request_of = stage.api("GET", f"projects/{stage.project['id']}/merge_requests/{number}")
    commit = stage.api("GET", f"projects/{stage.project['id']}/repository/commits/{urllib.parse.quote(request_of['source_branch'], safe='')}")
    check("the merge request is the server's, the commit alice's", request_of["author"]["username"] == stage.config["gitlab"]["username"]
          and commit["author_name"] == "alice" and "A2P-Agent: alice" in commit["message"], commit)
    changed = stage.diff(number)
    check("it adds one file", [(d["new_path"], d["new_file"]) for d in changed] == [(file, True)], changed)
    check("the phase is requested, and nothing is provisioned", stage.phase(a).startswith("requested") and get("namespace", "a2p-ns-e2e-a") is None)
    check("the server stops with 0", stage.stop() == 0)
    stage.start()
    status, _, again = stage.call("alice", "POST", "/capacities", body("e2e-a"), key)
    check("the same request after a restart gets the same receipt", (status, again) == (202, first), again)
    check("the same key for another request is refused", stage.outcome("alice", "POST", "/capacities", body("e2e-a", pods=6), key) == "idempotency_key_reused")
    check("a second request for it is refused", stage.outcome("alice", "POST", "/capacities", body("e2e-a")) == "change_in_progress")
    if format == 1:
        check("another agent does not see it", stage.outcome("bob", "GET", f"/capacities/{a}") == "not_found")
    else:  # the life before ended with a request of bob's for the same name
        check("another agent sees its own of before", (stage.capacity(a, "bob")["owner"], stage.capacity(a, "bob")["phase"]) == ("bob", "rejected"), stage.capacity(a, "bob"))
    check("another agent cannot have its name", stage.outcome("bob", "POST", "/capacities", body("e2e-a")) == "name_unavailable")
    check("there is still one merge request", stage.writes() == one, stage.writes())
    limits_of_the_server(stage, number)

    say("--- merge, provisioning, ready")
    until("the plan is passed", lambda plan: plan == "passed", lambda: stage.capacity(a)["change"]["plan"])
    stage.owner.merge(number)
    passed = stage.reaches(a, "ready")
    check("merged was not reported as provisioned", any(p.startswith("provisioning") for p in passed), passed)
    quota = get("resourcequota", "capacity", "a2p-ns-e2e-a")["spec"]["hard"]
    check(f"the quota on the cluster is {quota}", quota == {"requests.cpu": "500m", "requests.memory": "512Mi", "limits.memory": "512Mi", "pods": "5"})
    check("the namespace names its owner", get("namespace", "a2p-ns-e2e-a")["metadata"]["annotations"][OWNER] == json.loads(stage.a2p("inspect", "alice", "--json"))["id"])
    start = time.monotonic()
    # GitLab allows an account 30 searches in each minute: a read that needs one would fail here.
    with ThreadPoolExecutor(4) as pool:
        answers = list(pool.map(lambda _: stage.call("alice", "GET", f"/capacities/{a}")[0], range(61)))
    took = time.monotonic() - start
    check(f"61 reads in {took:.0f} s are all answered", set(answers) == {200} and took < 60, answers)

    say("--- change, and two requests that an owner decides otherwise")
    change = stage.submit("alice", "PUT", f"/capacities/{a}", {"parameters": {"cpu_millicores": 1000, "memory_mib": 1024, "pods": 6}})
    rejected = stage.submit("alice", "POST", "/capacities", body("e2e-c"))
    failing = stage.submit("alice", "POST", "/capacities", body("e2e-b"))
    check("an open change leaves the Capacity as it is", stage.phase(a).startswith("ready") and stage.capacity(a)["parameters"]["pods"] == 5)
    stage.owner.close(rejected)
    until("a request that the owner closes is rejected", lambda p: p.startswith("rejected"), lambda: stage.phase(c), 30)
    stage.owner.merge(change)
    stage.reaches(a, "ready")
    quota = get("resourcequota", "capacity", "a2p-ns-e2e-a")["spec"]["hard"]
    check(f"the quota on the cluster is {quota}", quota == {"requests.cpu": "1", "requests.memory": "1Gi", "limits.memory": "1Gi", "pods": "6"})

    say("--- failure half way, and its recovery")
    until("the open request can be merged without a rebase, though main moved", lambda m: m == "mergeable", lambda: stage.capacity(b)["change"]["mergeability"], 120)
    # The namespace is made, its quota is not.
    with refusing("/resourcequotas", "CREATE", "object.metadata.namespace == 'a2p-ns-e2e-b'"):
        stage.owner.merge(failing)
        stage.reaches(b, "failed (partially_applied)")
        states = {r["kind"]: r["state"] for r in stage.capacity(b)["resources"]}
        check(f"each resource has its own state: {states}", states["Namespace"] == "matching" and states["ResourceQuota"] == "absent")
        check("the Capacity of the other request is still ready", stage.phase(a).startswith("ready"))
    stage.owner.wait_for_main()
    stage.owner.apply_again(job)
    stage.reaches(b, "ready")

    def ran(identity):
        """Two executions, each as GitLab has it."""
        shown, both = stage.executed(identity, "failed", "succeeded")
        check("it says how it is made", (shown["module"], shown["format"]) == ("terraform", format), shown)
        for run in both:
            pipeline = stage.api("GET", f"projects/{stage.project['id']}/pipelines/{run['run_id']}")
            check(f"pipeline {pipeline['id']} is at its address", run["run_revision"] == pipeline["sha"] and run["run_url"].endswith(f"/pipelines/{pipeline['id']}"), run)
        check("the second one came later", both[0]["run_ended_at"] < both[1]["run_began_at"] < both[1]["run_ended_at"], both)
        table = stage.a2p("show", identity, command="capacity")
        check("an administrator reads both the page and the commit", both[1]["run_url"] in table and both[1]["run_revision"] in table, table)
    ran(b)

    say("--- an apply that the owner cancels, and runs again")
    stage.owner.canceled(stage.submit("alice", "PUT", f"/capacities/{a}", {"parameters": {"cpu_millicores": 1000, "memory_mib": 1024, "pods": 7}}), job)
    stage.reaches(a, "failed (execution_canceled)")
    stage.owner.apply_again(job)
    stage.reaches(a, "ready")
    ran(a)

    say("--- drift")
    kubectl("patch", "resourcequota", "capacity", "-n", "a2p-ns-e2e-a", "--type=merge", "--patch", '{"spec":{"hard":{"pods":"40"}}}')
    stage.reaches(a, "drifted (differs_from_main)", 90)
    stage.owner.apply_again(job)
    stage.reaches(a, "ready")

    say("--- release")
    releases = [stage.submit("alice", "POST", f"/capacities/{i}/release") for i in (a, b)]
    check("an open release leaves the Capacity as it is", stage.phase(a).startswith("ready") and get("namespace", "a2p-ns-e2e-a") is not None)
    for number in releases:
        stage.owner.merge(number)
    for i in (a, b):
        stage.reaches(i, "released")
        check(f"{i}: its namespace is gone", get("namespace", "a2p-ns-" + i.split(".")[1]) is None)
    check("it cannot be released twice", stage.outcome("alice", "POST", f"/capacities/{a}/release") == "already_released")
    last = stage.submit("bob", "POST", "/capacities", body("e2e-a"))
    check("the name is free for another agent, and the first one sees its own as it ended", stage.phase(a).startswith("released"), stage.phase(a))
    stage.owner.close(last)


def states(stage):
    """A state for each: what becomes of one is no matter of another, and nobody has to do more than start a job (ADR-0020)."""
    path, owner, project = "/capacities", stage.owner, f"projects/{stage.project['id']}"
    p, q, r, k = "namespace.e2e-p", "namespace.e2e-q", "namespace.e2e-r", "namespace.e2e-k"

    def uid(identity):
        return json.loads(stage.a2p("show", identity, "--json", command="capacity").splitlines()[-1])["uid"]

    def changed(identity, pods):
        return stage.submit("alice", "PUT", f"{path}/{identity}", {"parameters": namespace("", pods=pods)["parameters"]})

    def newest(before):
        """The apply that a merge has started since."""
        return until("the apply has a job that runs", bool, lambda: [j for j in owner.applies() if j["id"] > before and j["status"] == "running"], 120)[-1][0]

    say("--- two agents, two merges, and the cluster refuses one")
    numbers = [stage.submit(agent, "POST", path, namespace(f"e2e-{name}")) for agent, name in (("alice", "p"), ("bob", "q"))]
    with refusing("/resourcequotas", "CREATE", "object.metadata.namespace == 'a2p-ns-e2e-q'"):
        for number in numbers:
            owner.merge(number)
        stage.reaches(q, "failed (partially_applied)", agent="bob")
        stage.reaches(p, "ready")
        said = [c["message"] for c in stage.capacity(q, "bob")["conditions"]]
        check("bob reads what the job said of his", any(re.match(r"Pipeline \d+ did not apply it: .", m) for m in said), said)
        for job in owner.applies()[:2]:
            owner.ended(job)
        failed = next(j for j in owner.applies() if j["status"] == "failed")
    document = owner.said(failed, uid(q))
    states_of = {d["type"]: d["state"] for d in document["resources"]}
    check(f"the document says it: {document['message']}", (document["outcome"], states_of["kubernetes_namespace_v1"], states_of["kubernetes_resource_quota_v1"]) == (
        "failed", "matching", "absent"), document)
    owner.wait_for_main()
    owner.apply_again()
    stage.reaches(q, "ready", agent="bob")

    say("--- four merges while no runner works, and an old job that runs last")
    owner.wait_for_main()
    last = owner.applies()[0]["id"]
    with owner.paused():
        owner.merge(changed(p, 10))
        stage.reaches(p, "provisioning (awaiting_execution)")
        twenty = changed(p, 20)
        # Before its plan has begun, GitLab skips the plan for these words, and then refuses the merge.
        until("its plan has begun", bool, lambda: stage.api("GET", f"{project}/merge_requests/{twenty}")["head_pipeline"], 60)
        stage.api("PUT", f"{project}/merge_requests/{twenty}", {"title": "chore: twenty pods [skip ci]"})  # no word of a request keeps it from its apply
        owner.merge(twenty)
        owner.merge(stage.submit("alice", "POST", path, namespace("e2e-r")))
        stage.reaches(r, "provisioning (awaiting_execution)")
        owner.merge(stage.submit("alice", "POST", f"{path}/{r}/release"))
        jobs = until("each merge has its job, and none was canceled", lambda js: len(js) == 4 and {j["status"] for j in js} == {"pending"},
                     lambda: [j for j in owner.applies() if j["id"] > last], 120)[-1]
    stage.reaches(p, "ready")
    check("the newest value is there", quota_of("e2e-p")["pods"] == "20", quota_of("e2e-p"))
    stage.reaches(r, "released")
    check("a namespace that was released before a job made it was never made", get("namespace", "a2p-ns-e2e-r") is None)
    statuses = {j["id"]: owner.ended(j)["status"] for j in jobs}
    check(f"all four jobs ran: {statuses}", set(statuses.values()) == {"success"}, statuses)
    for job in (jobs[-1], jobs[1]):  # of the change to 10 pods, and of the creation of what is released
        again = owner.ended(owner.api("POST", f"{project}/jobs/{job['id']}/retry"))
        say(f"    job {job['id']}, run again as {again['id']}: {again['status']}")
    check("they undid nothing and made nothing again", quota_of("e2e-p")["pods"] == "20" and get("namespace", "a2p-ns-e2e-r") is None, quota_of("e2e-p"))
    check("and nothing else is said of them", (now := (stage.capacity(p)["phase"], stage.capacity(r)["phase"])) == ("ready", "released"), now)

    say("--- a job is killed when it has made a half")
    owner.wait_for_main()
    last = owner.applies()[0]["id"]
    number = stage.submit("alice", "POST", path, namespace("e2e-k"))
    with waiting("CREATE", "a2p-ns-e2e-k") as asked:
        owner.merge(number)
        asked()
        job = newest(last)
        killed(job)
    check("the job failed", owner.ended(job)["status"] == "failed")
    stage.reaches(k, "failed")
    made = get("namespace", "a2p-ns-e2e-k")["metadata"]["uid"]
    aged(uid(k))
    owner.apply_again()
    stage.reaches(k, "ready")
    check("the next one took the namespace over, and made none again", get("namespace", "a2p-ns-e2e-k")["metadata"]["uid"] == made)

    say("--- the job of a release is killed, and nobody does anything")
    owner.wait_for_main()
    last = owner.applies()[0]["id"]
    number = stage.submit("alice", "POST", f"{path}/{k}/release")
    with waiting("DELETE", "a2p-ns-e2e-k") as asked:
        owner.merge(number)
        asked()
        job = newest(last)
        killed(job)
    owner.ended(job)
    stage.reaches(k, "failed")
    check("its name is not free", stage.outcome("bob", "POST", path, namespace("e2e-k")) == "name_unavailable")
    aged(uid(k))
    kubectl("patch", "resourcequota", "capacity", "-n", "a2p-ns-e2e-p", "--type=merge", "--patch", '{"spec":{"hard":{"pods":"40"}}}')
    stage.reaches(p, "drifted (differs_from_main)", 90)
    night = owner.scheduled()
    check(f"the pipeline of the night looks and finishes: {night['refresh local']['status']}, {night['finish local']['status']}", set(night) == {"refresh local", "finish local"} and
          {j["status"] for j in night.values()} == {"success"}, night)
    stage.reaches(k, "released")
    check("its namespace is gone", get("namespace", "a2p-ns-e2e-k") is None)
    document = owner.said(night["refresh local"], uid(p))
    check("the look saw the quota that was edited, and left it", {d["type"]: d["state"] for d in document["resources"]}["kubernetes_resource_quota_v1"] == "different"
          and quota_of("e2e-p")["pods"] == "40", document)
    logs = {name: owner.said(night[name]) for name in night} | {"apply local": owner.said(jobs[0])}
    for name, command in ("refresh local", "plan"), ("finish local", "apply"), ("apply local", "apply"):
        found = re.search(r"identity: audience (\S+), subject (\S+)", logs[name])
        check(f"the token of {name} is for {command} alone, in this placement, and names this project by its number", found and found.groups() == (
            f"a2p:local:{command}", f"job_project_id:{stage.project['id']}:ref_type:branch:ref:main:ref_protected:true"), found and found.groups())

    say("--- a namespace is deleted by hand, and a state is lost")
    kubectl("delete", "namespace", "a2p-ns-e2e-q", "--timeout=120s")
    until("bob's is not ready any more", lambda phase: phase != "ready", lambda: stage.capacity(q, "bob")["phase"], 90)
    owner.api("POST", f"{project}/pipeline", {"ref": "main"})
    stage.reaches(p, "ready")
    owner.wait_for_main()
    check("everything was applied, and what held data was not made again", get("namespace", "a2p-ns-e2e-q") is None and stage.capacity(q, "bob")["phase"] != "ready", stage.capacity(q, "bob"))
    until("bob reads why", lambda conditions: any("is not made again" in c["message"] for c in conditions), lambda: stage.capacity(q, "bob")["conditions"], 60)
    kubectl("delete", "secret", f"tfstate-default-{uid(p)}-state", "-n", "terraform")
    owner.merge(stage.submit("bob", "POST", f"{path}/{q}/release"))
    owner.merge(stage.submit("alice", "POST", f"{path}/{p}/release"))
    stage.reaches(q, "released", agent="bob")
    stage.reaches(p, "released")
    check("without its state it was found and removed", get("namespace", "a2p-ns-e2e-p") is None)

    say("--- code from a2p's account")
    server = GitLab(stage.api.url, (stage.dir / "gitlab-token").read_text().strip())
    # Whoever runs this prints 42, which no file and no plan has.
    code = 'data "external" "e2e" { program = ["sh", "-c", "echo e2e-ran-$((6*7)) >&2; exit 1"] }\n'
    server("POST", f"{project}/repository/commits", {"branch": "a2p/e2e-code", "start_branch": "main", "commit_message": "chore: code", "actions": [
        {"action": "update", "file_path": ".gitlab-ci.yml", "content": "e2e:\n  script: [echo e2e-ran-$((6*7))]\n"},
        {"action": "create", "file_path": "capacity/terraform/local/namespace/e2e.tf", "content": code},
        {"action": "create", "file_path": "terraform/platform/e2e.tf", "content": code},
        {"action": "create", "file_path": "capacity/terraform/local/namespace/e2e-x.json", "content": "{}"}]})
    number = server("POST", f"{project}/merge_requests", {"source_branch": "a2p/e2e-code", "target_branch": "main", "title": "chore: code"})["iid"]
    [pipeline] = until("its merge request has a pipeline", bool, lambda: stage.api("GET", f"{project}/merge_requests/{number}/pipelines"), 120)[-1]
    jobs = {j["name"]: owner.ended(j) for j in stage.api("GET", f"{project}/pipelines/{pipeline['id']}/jobs")}
    check("its jobs are those of the branch pipelines", set(jobs) == {"plan local", "plan terraform/platform"}, set(jobs))
    logs = {name: owner.said(job) for name, job in jobs.items()}
    check("nothing of the branch ran", not any("e2e-ran-42" in log for log in logs.values()), logs)
    check(f"the plan of the platform is that of main, and the file without an id is refused: {jobs['plan local']['status']}",
          (jobs["plan terraform/platform"]["status"], jobs["plan local"]["status"]) == ("success", "failed") and "e2e-x.json has no uid" in logs["plan local"], logs)
    status, text, _ = stage.api.status("PUT", f"{project}/merge_requests/{number}/merge")
    check(f"nobody merges what its plan refuses: {status}", status == 405, text)
    owner.close(number)
    stage.api("DELETE", f"{project}/repository/branches/a2p%2Fe2e-code")
    status, text, _ = stage.api.status("POST", f"{project}/pipeline", {"ref": "main", "variables": [{"key": "A2P_PLACE", "value": "{}"}]})
    check(f"nobody overrides a variable: {status}", status in (400, 403), text)
    status, text, _ = stage.api.status("POST", f"{project}/repository/tags", {"tag_name": "main", "ref": "main"})
    check(f"nobody makes a tag called main: {status}", status in (400, 403), text)
    runners = [stage.api("GET", f"runners/{one['id']}") for one in stage.api("GET", "runners/all?per_page=100")]
    others = [one["description"] for one in runners if not one["locked"] or one["runner_type"] != "project_type"]
    check(f"none of the {len(runners)} runners takes jobs of another project", runners and not others, others)


def crossplane(stage):
    def body(name, description):
        return {"kind": "gitlab-group", "name": name, "parameters": {"description": description}}

    def in_gitlab(name):
        """The group as GitLab's administrator sees it, or None."""
        status, text, _ = stage.api.status("GET", f"groups/a2p-group-{name}?with_projects=false")
        group = json.loads(text) if status == 200 else {}
        # A former path answers with a redirect or with the renamed group.
        return group if group.get("path") == f"a2p-group-{name}" else None

    x, y, z = "gitlab-group.e2e-x", "gitlab-group.e2e-y", "gitlab-group.e2e-z"
    by_hand = kubectl("get", GROUPS, "-n", "gitlab-groups", "-o", "jsonpath={range .items[*]}{.metadata.uid} {.spec.forProvider.description}{'\\n'}{end}")

    say("--- policy")
    before = stage.writes()
    for what, description in [("a quick action", "/merge"), ("a mention", "Data @root"), ("a second line", "Data\n/approve"), ("nothing", "")]:
        check(f"a description with {what} is refused", stage.outcome("alice", "POST", "/capacities", body("e2e-x", description)) == "invalid_parameters")
    check("nothing was written", stage.writes() == before)

    say("--- request")
    number = stage.submit("alice", "POST", "/capacities", body("e2e-x", "Data team"))
    check("the phase is requested, and there is no group", stage.phase(x).startswith("requested") and in_gitlab("e2e-x") is None)
    stage.owner.merge(number)
    passed = stage.reaches(x, "ready")
    check("merged was not reported as provisioned", any(p.startswith("provisioning") for p in passed), passed)
    group = in_gitlab("e2e-x")
    check("GitLab has the group, private, with its description", (group["visibility"], group["description"]) == ("private", "Data team"), group)

    say("--- a change that the cluster refuses, then accepts")
    number = stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"description": "Data people"}})
    with refusing("groups.gitlab.m.crossplane.io/groups", "UPDATE", "object.metadata.name == 'a2p-group-e2e-x' && object.spec.forProvider.description == 'Data people'"):
        stage.owner.merge(number)
        stage.reaches(x, "failed (execution_failed)")
        applied = stage.capacity(x)["conditions"][1]
        check(f"Argo CD's message is reported: {applied['message'][-80:]}", "refused by the end-to-end test" in applied["message"], applied)
    stage.reaches(x, "ready")
    check("GitLab has the new description", in_gitlab("e2e-x")["description"] == "Data people")
    shown, both = stage.executed(x, "failed", "succeeded")
    check("it says how it is made", (shown["module"], shown["format"]) == ("crossplane", 1), shown)
    check("an operation has a time, and no page", all("run_began_at" in run and "run_url" not in run for run in both), both)

    say("--- a change that the cluster refuses, and that the owner corrects")
    number = stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"description": "Refused"}})
    with refusing("groups.gitlab.m.crossplane.io/groups", "UPDATE", "object.metadata.name == 'a2p-group-e2e-x' && object.spec.forProvider.description == 'Refused'"):
        stage.owner.merge(number)
        stage.reaches(x, "failed (execution_failed)")
        stage.owner.correct("platform/a2p-groups/e2e-x.json", '"Refused"', '"Corrected"')
        stage.reaches(x, "ready")
    check("alice and GitLab have the owner's description",
          (stage.capacity(x)["parameters"]["description"], in_gitlab("e2e-x")["description"]) == ("Corrected", "Corrected"))

    say("--- a provider error, while another request goes on")
    # Somebody has already taken the path in GitLab.
    taken = stage.api("POST", "groups", {"name": "a2p-group-e2e-y", "path": "a2p-group-e2e-y"})["id"]
    try:
        for name in ("e2e-y", "e2e-z"):
            stage.owner.merge(stage.submit("alice", "POST", "/capacities", body(name, "Data team")))
        stage.reaches(z, "ready")
        stage.reaches(y, "degraded (provider_error)")
        available = stage.capacity(y)["conditions"][2]
        check(f"Crossplane's message is reported: {available['message'][-80:]}", "taken" in available["message"], available)
        waited = [name for name in run("scripts/platform.sh", "waited").splitlines()
                  if get("application", name, "argocd")["status"]["health"]["status"] != "Healthy"]
        check("the platform's own Applications are healthy", not waited, waited)
    finally:
        stage.api("DELETE", f"groups/{taken}")  # GitLab renames it at once
    stage.reaches(y, "ready", 600)

    say("--- release, and the same name again")
    stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{x}/release"))
    stage.reaches(x, "released")
    check("the answer states GitLab's delay", "GitLab keeps the group" in stage.capacity(x)["conditions"][2]["message"])
    check("GitLab has no group at that path", in_gitlab("e2e-x") is None)
    kept = stage.api("GET", "groups?search=a2p-group-e2e-x&per_page=100")
    check("GitLab keeps it, renamed, until its own date", any(g["marked_for_deletion_on"] for g in kept), kept)
    stage.owner.merge(stage.submit("bob", "POST", "/capacities", body("e2e-x", "Another team")))
    until("bob's group is ready", lambda p: p.startswith("ready"), lambda: stage.capacity(x, "bob")["phase"])
    check("bob has the same name, in a new group", in_gitlab("e2e-x")["id"] != group["id"])
    for agent, identity in (("bob", x), ("alice", y), ("alice", z)):
        stage.owner.merge(stage.submit(agent, "POST", f"/capacities/{identity}/release"))
    for agent, identity in (("bob", x), ("alice", y), ("alice", z)):
        until(f"{identity} is released", lambda p: p == "released", lambda: stage.capacity(identity, agent)["phase"], RELEASED)
        say(f"ok  {identity} is released")
    application = get("application", "a2p-groups", "argocd")["status"]
    check("the last one is gone, and the Application has no error", application["health"]["status"] == "Healthy" and not application.get("conditions"), application.get("conditions"))
    after = kubectl("get", GROUPS, "-n", "gitlab-groups", "-o", "jsonpath={range .items[*]}{.metadata.uid} {.spec.forProvider.description}{'\\n'}{end}")
    check("the groups written by hand have not changed", after == by_hand, after)


def argocd(stage):
    def body(name, memory):
        return {"kind": "cache", "name": name, "parameters": {"memory_mib": memory}}

    def redis(name, *command):
        """A command to a cache from a pod of another namespace, by the address agents are given."""
        return kubectl("exec", "-n", "argocd", "deployment/argocd-redis", "--", "timeout", "10", "redis-cli", "-h", f"cache.a2p-cache-{name}.svc", *command)

    def others():
        """Every Application but those of this scenario, with what defines it."""
        listed = json.loads(kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "json"))["items"]
        return {a["metadata"]["name"]: (a["metadata"]["uid"], a["spec"]) for a in listed if not a["metadata"]["name"].startswith("a2p-cache")}

    x, y = "cache.e2e-x", "cache.e2e-y"
    before = others()

    say("--- policy")
    writes = stage.writes()
    for memory in (8, 512):
        check(f"{memory} MiB is out of the range", stage.outcome("alice", "POST", "/capacities", body("e2e-x", memory)) == "invalid_parameters")
    check("nothing was written", stage.writes() == writes)
    kinds = stage.call("alice", "GET", "/kinds")[1]["kinds"]
    check("the kind says that it has no access control", any("not for secrets" in k["description"] for k in kinds if k["kind"] == "cache"))

    say("--- request")
    stage.owner.merge(stage.submit("alice", "POST", "/capacities", body("e2e-x", 32)))
    passed = stage.reaches(x, "ready")
    check("merged was not reported as provisioned", any(p.startswith("provisioning") for p in passed), passed)
    check("another namespace writes a key and reads it", (redis("e2e-x", "SET", "k", "v"), redis("e2e-x", "GET", "k")) == ("OK", "v"))
    check("maxmemory is 32 MiB", redis("e2e-x", "CONFIG", "GET", "maxmemory").split() == ["maxmemory", "33554432"])

    say("--- change")
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 64}}))
    stage.reaches(x, "ready")
    check("maxmemory is 64 MiB", redis("e2e-x", "CONFIG", "GET", "maxmemory").split()[1] == "67108864")
    shown, _ = stage.executed(x, "succeeded")
    check("it says how it is made", (shown["module"], shown["format"]) == ("argocd", 1), shown)

    # Without a pod there is no cache, until Argo CD puts the Deployment back.
    for what, patch in (("another image", '{"spec":{"template":{"spec":{"containers":[{"name":"redis","image":"a2p.invalid/none:1"}]}}}}'),
                        ("no pod", '{"spec":{"replicas":0}}')):
        say(f"--- changed by hand: {what}")
        kubectl("patch", "deployment", "cache", "-n", "a2p-cache-e2e-x", "--type=merge", "--patch", patch)
        until("Argo CD has put it back", bool, lambda: (d := get("deployment", "cache", "a2p-cache-e2e-x"))["status"].get("observedGeneration") == d["metadata"]["generation"]
              and d["spec"]["replicas"] == d["status"].get("readyReplicas") == d["status"].get("updatedReplicas") == 1
              and "a2p.invalid" not in json.dumps(d["spec"]))
        stage.reaches(x, "ready")
        deployment = get("deployment", "cache", "a2p-cache-e2e-x")
        check("the cluster has its pod again", deployment["spec"]["replicas"] == deployment["status"].get("readyReplicas") == 1, deployment["status"])

    say("--- a cache that cannot start, while another goes on")
    number = stage.submit("alice", "POST", "/capacities", body("e2e-y", 16))
    # Somebody made the namespace beforehand, with a quota that admits no pod.
    kubectl("create", "namespace", "a2p-cache-e2e-y")
    kubectl("create", "quota", "none", "-n", "a2p-cache-e2e-y", "--hard=pods=0")
    stage.owner.merge(number)
    stage.reaches(y, "degraded (provider_error)")
    check("the other cache is still ready", stage.phase(x).startswith("ready"), stage.phase(x))
    kubectl("delete", "quota", "none", "-n", "a2p-cache-e2e-y")
    stage.reaches(y, "ready", 600)

    say("--- release")
    stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{y}/release"))
    # Argo CD can begin a repair while it deletes: here it does each time.
    until("the namespace is being deleted", bool, lambda: (get("namespace", "a2p-cache-e2e-y") or {"metadata": {}})["metadata"].get("deletionTimestamp"), 180, 0.2)
    kubectl("patch", "application", "a2p-cache-e2e-y", "-n", "argocd", "--type=merge", "--patch",
            '{"operation":{"initiatedBy":{"automated":true},"sync":{"prune":true},"retry":{"limit":2}}}')
    tried = until("the repair is refused", lambda m: "its Application is being deleted" in m,
                  lambda: get("application", "a2p-cache-e2e-y", "argocd")["status"]["operationState"].get("message", ""), 60)
    say(f"ok  a repair during the deletion makes nothing: {tried[-1][:90]}")
    kubectl("create", "namespace", "a2p-cache-e2e-z")  # as for another cache
    kubectl("delete", "namespace", "a2p-cache-e2e-z")
    stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{x}/release"))
    for identity in (x, y):
        stage.reaches(identity, "released")
        name = "a2p-cache-" + identity.split(".")[1]
        check(f"{identity}: its Application and its namespace are gone",
              get("application", name, "argocd") is None and get("namespace", name) is None)
    parent = get("application", "a2p-caches", "argocd")["status"]
    check("the last one is gone, and a2p-caches has no error", parent["health"]["status"] == "Healthy" and not parent.get("conditions"), parent.get("conditions"))
    check("no other Application has changed", others() == before)


def cache(name, memory=32):
    return {"kind": "cache", "name": name, "parameters": {"memory_mib": memory}}


def living(*names):
    """The pods and the namespaces of caches: the same objects as before, or not."""
    return [json.loads(kubectl("get", "namespaces", f"a2p-cache-{n}", "-o", "json"))["metadata"]["uid"] for n in names] + [
        p["metadata"]["uid"] for n in names for p in json.loads(kubectl("get", "pods", "-n", f"a2p-cache-{n}", "-o", "json"))["items"]]


def platform_script(*arguments):
    """scripts/platform.sh with the commit under test. Returns its exit code and what it said."""
    done = subprocess.run(["scripts/platform.sh", *arguments], text=True, capture_output=True, env=os.environ | {"GITLAB_MAIN": "HEAD"})
    return done.returncode, done.stdout + done.stderr


def gitops(stage):
    """GitLab is what Argo CD reads: what a merge does, and what the loss of GitLab or of the token does not do."""
    def git(token, *command):
        """Git from Argo CD's repository server, with a deploy token. Returns the exit code and the error."""
        done = subprocess.run(
            ["kubectl", "--context", CONTEXT, "-n", "argocd", "exec", "-i", "deploy/argocd-repo-server", "-c", "argocd-repo-server", "--", "sh", "-c",
             'read -r U && read -r P && export U P GIT_TERMINAL_PROMPT=0 && cd "$(mktemp -d)" && git init -q . && '
             'exec git -c user.name=x -c user.email=x@example.com -c credential.helper="!f() { echo username=\\$U; echo password=\\$P; }; f" "$@"', "-", *command],
            input="\n".join(token) + "\n", text=True, capture_output=True)
        return done.returncode, done.stderr

    def token():
        data = get("secret", "a2p-repository", "argocd")["data"]
        return tuple(base64.b64decode(data[key]).decode() for key in ("username", "password"))

    def wrong():
        return [line for line in run("scripts/platform.sh", "status").splitlines() if line.startswith("WRONG")]

    def tell(what, limit=420):
        """Until `platform.sh status` says that something is wrong: Argo CD hides it for minutes."""
        until(what, bool, wrong, limit, 10)
        say(f"ok  scripts/platform.sh status says: {wrong()[0][:160]}")

    x, y = "cache.e2e-x", "cache.e2e-y"
    say("--- request, change and release, with nothing run in the checkout")
    sources = {a["spec"]["source"]["repoURL"] for a in json.loads(kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "json"))["items"]}
    check("every Application reads GitLab", sources == {SOURCE}, sources)
    stage.owner.merge(stage.submit("alice", "POST", "/capacities", cache("e2e-x")))
    start = time.monotonic()
    stage.followed()
    delay = time.monotonic() - start
    check(f"Argo CD had the merge after {delay:.0f} s", delay < 120)
    stage.reaches(x, "ready")
    local = subprocess.run(["git", "cat-file", "-e", stage.main()], capture_output=True).returncode
    check("the merged commit is not in this checkout", local != 0)
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 64}}))
    stage.followed()
    stage.reaches(x, "ready")
    limit = get("deployment", "cache", "a2p-cache-e2e-x")["spec"]["template"]["spec"]["containers"][0]["args"]
    check("the cluster has the change", "64mb" in limit, limit)

    say("--- two merges at once, and a change by hand on main")
    first = stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 32}})
    second = stage.submit("bob", "POST", "/capacities", cache("e2e-y"))
    stage.owner.merge(first)
    stage.owner.merge(second)
    stage.reaches(x, "ready")
    until(f"{y} is ready", lambda p: p == "ready", lambda: stage.capacity(y, "bob")["phase"])
    say(f"ok  {y} is ready")
    stage.owner.correct("platform/a2p-caches/e2e-x.json", '"memoryMiB": 32', '"memoryMiB": 48')
    stage.followed()
    stage.reaches(x, "ready")
    check("alice sees what the owner wrote", stage.capacity(x)["parameters"] == {"memory_mib": 48}, stage.capacity(x)["parameters"])

    say("--- the token: what it can do, rotation, revocation")
    former = token()
    check("it reads the project", git(former, "ls-remote", SOURCE)[0] == 0)
    code, error = git(former, "-c", "alias.p=!git commit -q --allow-empty -m x && git push " + SOURCE + " HEAD:refs/heads/argocd", "p")
    check(f"it cannot push: {error.splitlines()[0]}", code != 0 and "403" in error, error)
    status = request("GET", f"{stage.api.url}/api/v4/projects/{stage.project['id']}", {"PRIVATE-TOKEN": former[1]})[0]
    check(f"it cannot use the API: {status}", status in (401, 403, 404))
    before = living("e2e-x", "e2e-y")
    run("scripts/gitlab.sh", "argocd")
    check("after the rotation, the former token is refused and the new one reads", git(former, "ls-remote", SOURCE)[0] != 0 and git(token(), "ls-remote", SOURCE)[0] == 0)
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 32}}))
    stage.followed()
    stage.reaches(x, "ready")
    before = living("e2e-x", "e2e-y")
    for t in stage.api("GET", f"projects/{stage.project['id']}/deploy_tokens"):
        stage.api("DELETE", f"projects/{stage.project['id']}/deploy_tokens/{t['id']}")
    say("    the token was revoked in GitLab")
    tell("the revoked token is noticed")
    check("nothing was removed or restarted", living("e2e-x", "e2e-y") == before)
    run("scripts/gitlab.sh", "argocd", "--if-needed")
    until("nothing is wrong any more", lambda w: not w, wrong, 180, 5)
    say("ok  scripts/gitlab.sh argocd made it work again")

    say("--- GitLab stopped, longer than Argo CD's patience")
    # No pod is admitted: what Argo CD keeps as it is, the Deployment, does not change.
    kubectl("create", "quota", "none", "-n", "gitlab", "--hard=pods=0")
    try:
        kubectl("delete", "pods", "-n", "gitlab", "-l", "app=gitlab", "--wait=true")
        tell("the absence of GitLab is noticed")
        check("nothing was removed or restarted", living("e2e-x", "e2e-y") == before)
    finally:
        kubectl("delete", "quota", "none", "-n", "gitlab")
    kubectl("delete", "replicasets", "-n", "gitlab", "-l", "app=gitlab")  # it would wait minutes before it tries again
    stage.gitlab_answers()
    until("nothing is wrong any more", lambda w: not w, wrong, 300, 5)
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 64}}))
    stage.followed()
    stage.reaches(x, "ready")
    say("ok  Argo CD goes on by itself")

    say("--- GitLab's Application deleted")
    volume = get("pvc", "gitlab", "gitlab")["metadata"]["uid"]
    before = living("e2e-x", "e2e-y")
    kubectl("delete", "application", "gitlab", "-n", "argocd", "--timeout=180s")
    until("GitLab is gone", lambda there: not there, lambda: kubectl("get", "pods", "-n", "gitlab", "-o", "name"), 180)
    check("its volume is still there", get("pvc", "gitlab", "gitlab")["metadata"]["uid"] == volume)
    code, said = platform_script("up")
    check("scripts/platform.sh up starts it again, with its projects", code == 0 and stage.api("GET", f"projects/root%2F{ASIDE}")["path"] == ASIDE, said[-1500:])
    stage.followed()
    check("nothing was removed or restarted", living("e2e-x", "e2e-y") == before)

    say("--- GitLab broken by a commit")
    image = re.search(r"image: (gitlab/\S+)", Path("platform/gitlab/gitlab.yaml").read_text())[1]
    stage.owner.correct("platform/gitlab/gitlab.yaml", image, "gitlab/gitlab-ce:0.0.0-none")
    until("GitLab does not answer", lambda up: not up, stage.api_answers, 240)
    code, said = platform_script("repair-gitlab")
    check("the repair makes GitLab answer, and keeps Argo CD stopped until main is corrected", code == 1 and stage.api_answers() and "Argo CD stays stopped" in said, said[-1500:])
    code, said = platform_script("up")
    check("up refuses meanwhile", code == 1 and "unfinished repair" in said, said[-1500:])
    stage.owner.correct("platform/gitlab/gitlab.yaml", "gitlab/gitlab-ce:0.0.0-none", image)
    code, said = platform_script("repair-gitlab")
    check("once it is corrected, Argo CD runs again", code == 0, said[-1500:])
    stage.followed()
    until("nothing is wrong any more", lambda w: not w, wrong, 300, 5)
    check("GitLab still answers, with Argo CD at work", stage.api_answers() and argo("gitlab")[1:] == ("Healthy", []), argo("gitlab"))
    check("nothing was removed or restarted", living("e2e-x", "e2e-y") == before)

    say("--- release")
    for agent, identity in (("alice", x), ("bob", y)):
        stage.owner.merge(stage.submit(agent, "POST", f"/capacities/{identity}/release"))
    for agent, identity in (("alice", x), ("bob", y)):
        until(f"{identity} is released", lambda p: p == "released", lambda: stage.capacity(identity, agent)["phase"], RELEASED)
        name = "a2p-cache-" + identity.split(".")[1]
        check(f"{identity} is released: its Application and its namespace are gone", get("application", name, "argocd") is None and get("namespace", name) is None)


def administrator():
    """GitLab with the administrator's token, made again when GitLab is new."""
    run("scripts/gitlab.sh", "token")
    store = Path(os.environ.get("XDG_CONFIG_HOME", Path.home() / ".config")) / "a2p"
    return GitLab(run("scripts/gitlab.sh", "url"), (store / "gitlab-token").read_text().strip())


def numbers():
    """GitLab's number for each group that Crossplane has."""
    objects = json.loads(kubectl("get", GROUPS, "-A", "-o", "json"))["items"]
    return {f"{o['kind']} {o['metadata']['name']}": o["metadata"]["annotations"].get("crossplane.io/external-name") for o in objects}


def project_runners(api):
    return [api("GET", f"runners/{runner['id']}") for runner in api("GET", f"projects/root%2F{PROJECT}/runners?type=project_type")]


def groups_and_runners(api):
    """The groups, which Crossplane makes, and the runners of the project, which scripts/gitlab.sh makes."""
    runners = project_runners(api)
    return sorted(run("scripts/gitlab.sh", "groups").splitlines()), sorted((r["description"], r["access_level"], r["tag_list"]) for r in runners)


def rebuild():
    """The cluster is deleted and made again from the commit; then the ways to lose GitLab's volume."""
    paths = {"cache.e2e-x": "platform/a2p-caches/e2e-x.json", "namespace.e2e-x": "capacity/terraform/local/namespace/e2e-x.json",
             "namespace.e2e-w": "terraform/platform/capacity/e2e-w.json"}  # the last one as before a2p offered another way
    state = Path(os.environ.get("XDG_STATE_HOME", Path.home() / ".local/state")) / "a2p"
    file = f"projects/root%2F{PROJECT}/repository/files/{{}}"
    main_branch = f"projects/root%2F{PROJECT}/repository/branches/main"

    def files(api, method, text, contents):
        for path, content in contents.items():
            api(method, file.format(urllib.parse.quote(path, safe="")), {"branch": "main", "commit_message": text} | ({"content": content} if content else {}))

    def requested():
        """What was requested: the same objects as before, or not. None while one is not there or not at work."""
        quotas, cache_ = [get("resourcequota", "capacity", f"a2p-ns-e2e-{n}") for n in "xw"], get("deployment", "cache", "a2p-cache-e2e-x")
        if not all(quotas) or not cache_ or cache_["status"].get("readyReplicas") != 1:
            return None
        return [*(q["metadata"]["uid"] for q in quotas), *(get("namespace", f"a2p-ns-e2e-{n}")["metadata"]["uid"] for n in "xw"), *living("e2e-x")]

    def saved():
        return max(state.glob("gitlab-main-*.bundle"), key=lambda f: f.stat().st_mtime)

    api = administrator()
    if found := existing(api):
        raise SystemExit("e2e: a Capacity exists, and this run would destroy it:\n  " + "\n  ".join(found))

    say("--- from an empty cluster")
    main = api("GET", main_branch)["commit"]["id"]
    code, said = platform_script("down")
    check("scripts/platform.sh down saves GitLab's main and removes everything", code == 0, said[-1500:])
    check(f"the backup is whole: {saved().name}", run("git", "bundle", "verify", str(saved())) and run("git", "bundle", "list-heads", str(saved())).startswith(main))
    run("scripts/kind.sh", "down")
    check("there is no cluster", CONTEXT.removeprefix("kind-") not in run("kind", "get", "clusters").split())
    start = time.monotonic()
    code, said = platform_script("up", "--no-wait")
    check(f"up --no-wait returns after {time.monotonic() - start:.0f} s", code == 0, said[-1500:])
    until("the rest is installed in the background", lambda at_work: not at_work, lambda: subprocess.run(
        ["pgrep", "-f", r"platform\.sh up --background"], capture_output=True).returncode == 0, 2400, 5)
    log = (state / "platform.log").read_text()
    check(f"the platform runs after {time.monotonic() - start:.0f} s", "platform: up failed" not in log, log[-1500:])
    applications = {a["metadata"]["name"]: (a["spec"]["source"]["repoURL"], a["status"]["sync"]["status"]) for a in json.loads(
        kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "json"))["items"]}
    check(f"{len(applications)} Applications are synced from GitLab", set(applications.values()) == {(SOURCE, "Synced")}, applications)
    revision = get("deployment", "gitlab", "gitlab")["metadata"]["annotations"]["deployment.kubernetes.io/revision"]
    pods = json.loads(kubectl("get", "pods", "-n", "gitlab", "-l", "app=gitlab", "-o", "json"))["items"]
    check("Argo CD adopted GitLab without a restart", revision == "1" and [p["status"]["containerStatuses"][0]["restartCount"] for p in pods] == [0], revision)

    run("scripts/database.sh", "setup") # as docs/how-to/recover.md: the new database knows no role
    with Stage() as stage:
        say("--- requests in the new cluster")
        contents = {}
        for identity, body in ("cache.e2e-x", cache("e2e-x")), ("namespace.e2e-x", namespace("e2e-x")), ("namespace.e2e-w", namespace("e2e-w")):
            if identity == "namespace.e2e-w":
                stage.config["offerings"] = []
                stage.restart()
            stage.owner.merge(stage.submit("alice", "POST", "/capacities", body))
            stage.reaches(identity, "ready")
            path = paths[identity]
            content = stage.api.status("GET", f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote(path, safe='')}/raw?ref=main")[1]
            # These are released below, and an id that has ended does not come back.
            contents[path] = re.sub(r"cap-[0-9a-f]{32}", f"cap-{secrets.token_hex(16)}", content)
        for identity in paths:
            stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{identity}/release"))
            stage.reaches(identity, "released")

    say("--- the machine restarts, and only the cluster comes back")
    api = administrator()
    backups = Path(tempfile.mkdtemp(prefix="a2p-e2e-"))
    run("scripts/gitlab.sh", "backup", str(backups / "older.bundle"))
    files(api, "POST", "chore(capacity): create e2e-x", contents)
    until("what was requested is there", bool, requested, 600)
    restarted = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    run("docker", "restart", f"{CONTEXT.removeprefix('kind-')}-control-plane")

    def compared():
        try:
            return all(a["status"]["reconciledAt"] > restarted and a["status"]["sync"]["status"] == "Synced" and not a["status"].get("conditions")
                       for a in json.loads(kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "json"))["items"])
        except (RuntimeError, KeyError):
            return False
    until("every Application compares with GitLab again", bool, compared, 900, 5)
    say("ok  every Application compares with GitLab again, with nothing run on the machine")

    say("--- GitLab loses its volume while what was requested lives")
    until("GitLab answers", bool, lambda: api.status("GET", "version")[0] == 200, 600, 5)
    before = until("what was requested is there", bool, requested, 300)[-1]
    made, former = groups_and_runners(api), numbers()
    run("scripts/gitlab.sh", "backup", str(backups / "main.bundle"))
    kubectl("delete", "deployment/gitlab", "pvc/gitlab", "-n", "gitlab", "--timeout=180s")
    code, said = platform_script("up")
    check("up does not fill the new GitLab with less than the cluster has, and names it", code == 1 and all(path in said for path in contents), said[-1500:])
    done = subprocess.run(["scripts/gitlab.sh", "push"], text=True, capture_output=True, env=os.environ | {"GITLAB_MAIN": str(backups / "older.bundle")})
    check("nor does push with a backup that is older", done.returncode == 1 and all(path in done.stderr for path in contents), done.stderr)
    api = administrator()
    # Takes the number that a group of Crossplane had, so that the others come to other numbers too.
    first = api("POST", "groups", {"name": "e2e-first", "path": "e2e-first"})["id"]
    check("no pipeline was started", api("GET", f"projects/root%2F{PROJECT}/pipelines") == [])
    check("nothing requested was removed or restarted", requested() == before)
    run("scripts/gitlab.sh", "push", env=os.environ | {"GITLAB_MAIN": str(backups / "main.bundle")})
    code, said = platform_script("up")
    check("with the backup, up ends with 0", code == 0, said[-1500:])
    api("DELETE", f"groups/{first}")
    now = groups_and_runners(api)
    check("the same groups and runners are made again, each with its own place and rights", all(made) and now == made, f"{made}, then {now}")
    check("although this GitLab gives the groups other numbers", numbers() != former, former)
    until("both runners take jobs again", lambda s: s == ["online", "online"], lambda: [r["status"] for r in project_runners(api)], 300)
    project = api("GET", f"projects/root%2F{PROJECT}")["id"]
    check("main is applied", Owner(api, project).wait_for_main(pushed=True) == "success")
    check("nothing requested was removed or restarted", requested() == before)

    say("--- down with what was requested, then up from the backup it made")
    code, said = platform_script("down")
    check("down ends with 0", code == 0, said[-1500:])
    check("what was requested is gone", all(get("namespace", name) is None for name in ("a2p-ns-e2e-x", "a2p-ns-e2e-w", "a2p-cache-e2e-x")))
    done = subprocess.run(["scripts/platform.sh", "up"], text=True, capture_output=True, env=os.environ | {"GITLAB_MAIN": str(saved())})
    check("up from the backup ends with 0", done.returncode == 0, (done.stdout + done.stderr)[-1500:])
    until("what was requested is there again", bool, requested, 600)
    say("ok  what was requested is there again")
    api = administrator()
    files(api, "DELETE", "chore(capacity): release e2e-x", dict.fromkeys(contents))
    until("the last ones are removed once their files are", lambda left: not left, lambda: [
        n for n in kubectl("get", "namespaces,applications.argoproj.io", "-A", "-o", "name").splitlines() if re.search(r"/a2p-(ns|cache)-", n)], 600)
    say("ok  the last ones are removed once their files are")


def agents(stage):
    """The registry: each act of the administrator counts from the next request, with the server running."""
    path, x = "/capacities", "cache.e2e-x"

    def status(agent, token=None, profile=None):
        """What an agent gets for a simple reading."""
        headers = {"Authorization": f"Bearer {token or stage.tokens[agent]}", "UCP-Agent": f'profile="{stage.profile(profile or agent)}"'}
        return request("GET", f"{stage.url}/v1{path}", headers, context=stage.trust)[0]

    def record(agent):
        return json.loads(stage.a2p("inspect", agent, "--json"))

    say("--- identity")
    alice = record("alice")
    check(f"alice is {alice['id']}, recorded by {alice['created_by']}", alice["status"] == "active" and alice["created_by"] == "operator", alice)
    check("both agents are served", (status("alice"), status("bob")) == (200, 200))
    check("an unknown token is refused with 401", status("alice", secrets.token_hex(32)) == 401)
    check("the profile of another agent is refused with 403", status("alice", profile="bob") == 403)
    check("a name in use is refused", "alice" in stage.a2p("create", "--name", "alice", "--owner", "x", "--profile", "https://x.example/x", "--policy", stage.policy(), code=1))
    check("the server's connection cannot create an agent", stage.a2p(
        "create", "--name", "mallory", "--owner", "x", "--profile", "https://x.example/x", "--policy", stage.policy(), database="server.url", code=1))
    check("nor suspend one", stage.a2p("suspend", "bob", database="server.url", code=1) and record("bob")["status"] == "active")

    say("--- policy")
    stage.owner.merge(stage.submit("alice", "POST", path, cache("e2e-x")))
    stage.reaches(x, "ready")
    wanted = {"kind": "namespace", "name": "e2e-y", "parameters": {"cpu_millicores": 1000, "memory_mib": 512, "pods": 5}}
    before = stage.writes()
    stage.a2p("update", "alice", "--policy", stage.policy(kinds={"namespace": {"max": {"cpu_millicores": 500}}}))
    check("a lowered limit counts at once", stage.outcome("alice", "POST", path, wanted) == "limit_exceeded")
    check("so does a kind that was withdrawn", stage.call("alice", "POST", path, cache("e2e-z"))[0] == 403)
    check("bob's limits are his own", (stage.call("bob", "GET", "/kinds")[1]["kinds"] != stage.call("alice", "GET", "/kinds")[1]["kinds"]))
    check("nothing was written", stage.writes() == before)
    check("a typing error is refused and named", "cpu_milicores" in stage.a2p(
        "update", "alice", "--policy", stage.policy(kinds={"namespace": {"max": {"cpu_milicores": 1}}}), code=1))
    check("every version is kept", [p["document"]["kinds"]["namespace"]["max"]["cpu_millicores"] for p in sorted(record("alice")["policies"], key=lambda p: p["version"])] == [1000, 1000, 500], record("alice")["policies"])

    say("--- suspension")
    stage.a2p("suspend", "alice")
    check("a suspended agent is refused with 403", (status("alice"), stage.call("alice", "POST", f"{path}/{x}/release")[0]) == (403, 403))
    check("the other is served", status("bob") == 200)
    check("its Capacity stays", living("e2e-x")[0] is not None)
    stage.a2p("reactivate", "alice")
    check("the same token works once it is reactivated", status("alice") == 200)

    say("--- tokens")
    stage.former.append(stage.tokens["alice"])
    stage.tokens["alice"] = stage.a2p("rotate-token", "alice")
    check("without an overlap, only the new token works", (status("alice", stage.former[-1]), status("alice")) == (401, 200))
    stage.former.append(stage.tokens["alice"])
    stage.tokens["alice"] = stage.a2p("rotate-token", "alice", "--overlap", "1h")
    check("with one, both do", (status("alice", stage.former[-1]), status("alice")) == (200, 200))
    ending = max((c for c in record("alice")["credentials"] if c["expires_at"]), key=lambda c: c["expires_at"])["id"]
    stage.a2p("revoke-token", "alice", ending)
    check("a revoked token stops at once, and not the other", (status("alice", stage.former[-1]), status("alice")) == (401, 200))
    now = record("alice")
    check("the identity and the policy are the same", (now["id"], len(now["policies"])) == (alice["id"], 3), now)
    check("its Capacity is still its own", stage.capacity(x)["phase"] == "ready")

    say("--- an agent of 2027-01-01, which has no word for an engine")
    neutral(stage)

    say("--- the database restarts")
    kubectl("delete", "pod/a2p-database-0", "-n", "a2p-database", "--timeout=120s")
    until("the server is ready again", lambda s: s == 200, lambda: request("GET", f"{stage.url}/readyz", {}, context=stage.trust)[0], 120, 1)
    check("the same server serves the same agents", (stage.server.poll(), status("alice"), status("bob")) == (None, 200, 200))
    check("the server stops with 0", stage.stop() == 0)
    stage.start()
    check("a new server too", (status("alice"), status("bob"), record("alice")["id"]) == (200, 200, now["id"]))

    say("--- revocation")
    stage.a2p("revoke", "bob")
    check("a revoked agent is refused with 401", status("bob") == 401)
    check("it cannot come back", stage.a2p("reactivate", "bob", code=1))
    check("its record stays", record("bob")["status"] == "revoked")
    stage.owner.merge(stage.submit("alice", "POST", f"{path}/{x}/release"))
    stage.reaches(x, "released")
    say("ok  alice released what its policy does not allow any more")

    say("--- secrets")
    events = {e["type"] for agent in ("alice", "bob") for e in record(agent)["events"]}
    check(f"the acts are recorded: {', '.join(sorted(events))}", len(events) >= 7, events)
    dump = kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "pg_dump", "--username=postgres", "--inserts", "e2e")
    everything = [*stage.tokens.values(), *stage.former]
    check(f"none of the {len(everything)} tokens is in the database or in what the commands print", not [
        t for t in everything if t in dump or t in stage.a2p("list") + stage.a2p("inspect", "alice") + stage.a2p("inspect", "bob")])
    digests = [hashlib.sha256(t.encode()).hexdigest() for t in everything]
    recorded = [line for line in dump.splitlines() if line.startswith("INSERT INTO public.event")]
    check(f"nor a digest of one in the {len(recorded)} events", recorded and not [d for d in digests if any(d in line for line in recorded)])
    check("the digests are where they must be", all(d in dump for d in digests))


def systems(at, said):
    """Where an answer names a system in what is for programs: not in a message, a description, an address or the name of the kind gitlab-group."""
    word = re.compile("argo|crossplane|terraform|kubernetes|gitlab(?!-group)", re.IGNORECASE)
    if isinstance(said, dict):
        return [f"{at}.{member}" for member in said if word.search(member)] + [
            found for member, value in said.items() if member not in ("message", "description", "url") for found in systems(f"{at}.{member}", value)]
    if isinstance(said, list):
        return [found for value in said for found in systems(f"{at}[]", value)]
    return [f"{at} = {said}"] if isinstance(said, str) and word.search(said) else []


def neutral(stage):
    """Carol, whose profile declares every version, has a Capacity of each engine. Then its profile declares the former versions only."""
    path, started = "/capacities", len(stage.answers)
    hers = {"namespace.e2e-n": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, "gitlab-group.e2e-g": {"description": "Data team"}, "redis.e2e-r": {"plan": "small"},
            "attachment.e2e-a": {"service": "redis.e2e-r", "namespace": "e2e-n", "alias": "cache", "rotation": 1}}
    kinds = {i.split(".")[0]: {} for i in hers}
    stage.declared["carol"] = VERSIONS[2]
    stage.tokens["carol"] = stage.a2p("create", "--name", "carol", "--owner", "e2e", "--profile", stage.profile("carol"), "--policy", stage.policy(kinds=kinds))
    for i, parameters in hers.items():
        kind, name = i.split(".")
        stage.owner.merge(stage.submit("carol", "POST", path, {"kind": kind, "name": name, "parameters": parameters}))
    for i in hers:
        stage.reaches(i, "ready", agent="carol")

    def read():
        return {at: stage.call("carol", "GET", at)[1] for at in ("/kinds", path, *(f"{path}/{i}{what}" for i in hers for what in ("", "/history")))}

    def states(answers):
        said = [answers[f"{path}/{i}"]["capacity"] for i in hers]
        return [(c["phase"], c["reason"], [(o["type"], o["status"], o["reason"]) for o in c["conditions"]]) for c in said]
    latest = read()
    check(f"its {len(latest)} answers are of 2027-01-01", {negotiated(a) for a in latest.values()} == {VERSIONS[2]})
    found = systems("$", latest)
    check("what they say to a program names no system", not found, found)
    connections = {i: latest[f"{path}/{i}"]["capacity"].get("connection") for i in hers}
    check("the redis has an interface and attributes", connections["redis.e2e-r"] == {
        "interface": "redis", "attributes": {"host": "redis.a2p-redis-e2e-r.svc", "port": 6379}}, connections)
    delivered = connections["attachment.e2e-a"]
    check("the attachment has the same interface, and the Secret with the keys that it names", delivered["interface"] == "redis" and
          sorted(secret(delivered["secret"]["namespace"], delivered["secret"]["name"])) == sorted(delivered["secret"]["keys"]), delivered)
    executions = {i: latest[f"{path}/{i}/history"]["history"]["requests"][0].get("execution") for i in hers}
    check("each request has its execution, whatever the engine", all(e and e["id"] and set(e) <= {"id", "began_at", "ended_at"} for e in executions.values()), executions)
    wrong = invalid(VERSIONS[2], map(json.loads, stage.answers[started:]))
    check(f"the {len(stage.answers) - started} answers are valid against the schemas of 2027-01-01", not wrong, wrong[:2000])

    stage.declares("carol", VERSIONS[1], kinds=kinds)
    former = read()
    check("with a profile of the former versions, each Capacity is in the same state", states(former) == states(latest), (states(former), states(latest)))
    engines = {i: former[f"{path}/{i}"]["capacity"]["provisioner"] for i in hers}
    check(f"and names its engine: {engines}", set(engines.values()) == {"terraform", "crossplane", "argocd"}, engines)
    wrong = invalid(VERSIONS[1], former.values())
    check("these are valid against the schemas of 2026-12-25", not wrong, wrong[:2000])
    released(stage, ("carol", "attachment.e2e-a"))
    released(stage, *(("carol", i) for i in hers if i != "attachment.e2e-a"))


def recovery(stage):
    """What was accepted is never lost, doubled or without an owner, whatever stops and whenever."""
    path = "/capacities"
    commits, merge_requests = "/repository/commits", "/merge_requests"

    def requests(name):
        """What the database has of a name, the oldest request first."""
        return sql(f"""
            SELECT coalesce(json_agg(r ORDER BY r.created_at), '[]') FROM (
              SELECT r.status, r.reason, r.merge_request AS number, a.name AS agent, c.ended_at IS NULL AS lives, r.created_at
                FROM request r JOIN capacity c ON c.uid = r.capacity_uid JOIN agent a ON a.id = c.agent_id
               WHERE c.kind = 'cache' AND c.name = '{name}') r""")

    def status(name):
        return [(r["status"], r["reason"]) for r in requests(name)]

    def merge_requests_of(name):
        """What GitLab has of it."""
        return [m["iid"] for m in stage.api("GET", f"projects/{stage.project['id']}/merge_requests?state=all&per_page=100")
                if m["source_branch"].startswith(f"a2p/cache/{name}/")]

    def ask(name, key, agent="alice", url=None, memory=32):
        """The outcome of a request, or None when the connection broke."""
        try:
            code, answer, text = stage.call(agent, "POST", path, cache(name, memory), key, url)
        except OSError:
            return None, ""
        return (code, text) if code == 202 else (answer.get("code") or answer["messages"][0]["code"], text)

    def one(name, what):
        """One request, one merge request, and the same number on both sides."""
        there, known = merge_requests_of(name), [r["number"] for r in requests(name)]
        check(f"{what}: one request, one merge request", len(there) == 1 and known == there, f"GitLab {there}, database {known}")

    def closed(*names):
        """The owner closes them; the server records it by itself."""
        for name in names:
            stage.owner.close(max(merge_requests_of(name)))
        until("the server has seen that they are closed", lambda s: s == {"rejected"}, lambda: {requests(name)[-1]["status"] for name in names}, 30, 1)

    def kill():
        stage.kills += 1
        stage.server.kill()
        stage.server.wait()

    config, gitlab = stage.dir / "config.json", stage.config["gitlab"]["url"]
    relay = Relay(gitlab)
    stage.restart(gitlab={"url": relay.url})

    say("--- two servers")
    with stage.second() as second:
        with ThreadPoolExecutor(20) as pool:
            got = list(pool.map(lambda n: ask("e2e-a", None, ("alice", "bob")[n % 2], (stage.url, second)[n // 2 % 2])[0], range(20)))
        check("20 requests of two agents for one name, through two servers: one is accepted",
              got.count(202) == 1 and set(got) <= {202, "change_in_progress", "name_unavailable"}, got)
        one("e2e-a", "they")
        key = secrets.token_hex(16)
        with ThreadPoolExecutor(10) as pool:
            got = list(pool.map(lambda n: ask("e2e-b", key, url=(stage.url, second)[n % 2]), range(10)))
        receipt = ask("e2e-b", key)
        check("the same request 10 times at once gets one receipt", receipt[0] == 202 and {g for g in got if g[0] != "outcome_unknown"} <= {receipt}, got)
        one("e2e-b", "it")
        check("the same key for another request is refused", ask("e2e-b", key, memory=64)[0] == "idempotency_key_reused")
    closed("e2e-a", "e2e-b")

    say("--- GitLab does it, and its answer is lost")
    for name, call in ("e2e-c", commits), ("e2e-d", merge_requests):
        relay.breaks("after", call, name)
        key = secrets.token_hex(16)
        until("the same key gets its receipt", lambda o: o == 202, lambda: ask(name, key)[0], 120)
        check("the answer was lost", not relay.accidents)
        one(name, f"answer of {call} lost")
    closed("e2e-c", "e2e-d")

    say("--- the server is killed, and the agent never comes back")
    keys = {}
    for name, when, call in ("e2e-e", "before", commits), ("e2e-f", "after", commits), ("e2e-g", "after", merge_requests):
        relay.breaks(when, call, name, kill)
        keys[name] = secrets.token_hex(16)
        check(f"killed {when} {call}: no answer, and the request is recorded", ask(name, keys[name])[0] is None and status(name) == [("queued", None)], status(name))
        stage.start()
    start = time.monotonic()
    until("all are submitted", lambda s: s == {"submitted"}, lambda: {requests(name)[-1]["status"] for name in keys}, 150)
    say(f"ok  all are submitted {time.monotonic() - start:.0f} s after the last start")
    for name, key in keys.items():
        one(name, name)
        check("the key gets the receipt", ask(name, key)[0] == 202)
    closed(*keys)

    say("--- GitLab stops answering once the request is recorded")
    key = secrets.token_hex(16)
    relay.breaks("before", commits, "e2e-h", lambda: setattr(relay, "down", True))
    check("the agent is told to repeat it", ask("e2e-h", key)[0] == "outcome_unknown")
    check("another request is not recorded", ask("e2e-i", None)[0] == "upstream_unavailable" and status("e2e-i") == [])
    time.sleep(20)
    check("the first one waits", status("e2e-h") == [("queued", None)], status("e2e-h"))
    relay.down = False
    until("it is submitted", lambda s: s == [("submitted", None)], lambda: status("e2e-h"), 90)
    one("e2e-h", "GitLab away")
    check("the key gets the receipt", ask("e2e-h", key)[0] == 202)
    closed("e2e-h")

    say("--- the database restarts")
    key, node = secrets.token_hex(16), kubectl("get", "nodes", "-o", "name").strip()
    before = stage.writes()
    kubectl("cordon", node)  # or it is back before anybody asks
    try:
        kubectl("delete", "pod/a2p-database-0", "-n", "a2p-database", "--timeout=120s")
        away = [ask("e2e-j", key)[0] for _ in range(3)]
        ready = request("GET", f"{stage.url}/readyz", {}, context=stage.trust)[0]
    finally:
        kubectl("uncordon", node)
    seen = until("the request is accepted once it is back", lambda o: o == 202, lambda: ask("e2e-j", key)[0], 120, 1)
    check("without it the server says that it is not ready", ready == 503, ready)
    check(f"until then it was refused: {away}", set(away) == {"upstream_unavailable"} and before[1] + 1 == stage.writes()[1], (away, seen))
    one("e2e-j", "database away")
    closed("e2e-j")

    say("--- merged before the server knew its number")
    relay.breaks("after", merge_requests, "e2e-m", kill)
    key = secrets.token_hex(16)
    check("killed before it was recorded", ask("e2e-m", key)[0] is None and requests("e2e-m")[0]["number"] is None)
    stage.owner.merge(merge_requests_of("e2e-m")[0])
    stage.start()
    until("the server finds it merged", lambda s: s == [("merged", None)], lambda: status("e2e-m"), 150)
    one("e2e-m", "merged unseen")
    check("the key gets the receipt", ask("e2e-m", key)[0] == 202)
    stage.reaches("cache.e2e-m", "ready")

    say("--- decided while no server runs")
    merged, rejected = (stage.submit("alice", "POST", path, cache(name)) for name in ("e2e-p", "e2e-q"))
    check("the server stops with 0", stage.stop() == 0)
    stage.owner.merge(merged)
    stage.owner.close(rejected)
    stage.start()
    until("both decisions are recorded", lambda s: s == ("merged", "rejected"), lambda: tuple(requests(name)[-1]["status"] for name in ("e2e-p", "e2e-q")), 60, 1)
    say("ok  both decisions are recorded")
    stage.reaches("cache.e2e-p", "ready")

    say("--- a merge request is deleted")
    number = stage.submit("alice", "POST", path, cache("e2e-r"))
    stage.api("DELETE", f"projects/{stage.project['id']}/merge_requests/{number}")
    stage.submit("alice", "POST", path, cache("e2e-r"))
    check("the name is free again, and the record says why", status("e2e-r") == [("rejected", "merge_request_gone"), ("submitted", None)], status("e2e-r"))
    closed("e2e-r")

    say("--- the owner takes a Capacity off main, and another agent asks for its name")
    file = urllib.parse.quote("platform/a2p-caches/e2e-p.json", safe="")
    stage.api("DELETE", f"projects/{stage.project['id']}/repository/files/{file}", {"branch": "main", "commit_message": "chore: by hand"})
    until("bob gets the name once nothing is left of it", lambda o: o == 202, lambda: ask("e2e-p", None, "bob")[0], 300, 5)
    owners = [(r["agent"], r["lives"]) for r in requests("e2e-p")]
    check("the name has another owner, and its history stays", owners == [("alice", False), ("bob", True)], owners)
    check("alice sees how hers ended, not bob's", stage.phase("cache.e2e-p").startswith("released") and
          stage.outcome("alice", "PUT", f"{path}/cache.e2e-p", {"parameters": {"memory_mib": 64}}) == "already_released", stage.phase("cache.e2e-p"))
    closed("e2e-p")

    say("--- an agent is revoked before its request reached GitLab")
    relay.breaks("before", commits, "e2e-s", kill)
    check("killed before the commit", ask("e2e-s", None, "bob")[0] is None)
    stage.a2p("revoke", "bob")
    stage.start()
    until("it is given up", lambda s: s == [("not_submitted", "agent_inactive")], lambda: status("e2e-s"), 150)
    check("nothing of it is in GitLab", merge_requests_of("e2e-s") == [])

    def registry(*arguments):
        """`a2p registry import`: what it records, and what it leaves."""
        done = subprocess.run(["dist/a2p", "registry", "import", "--config", str(config), "--database", str(stage.database / "admin.url"), *arguments],
                              text=True, capture_output=True)
        print("".join(f"           {line}\n" for line in (done.stdout + done.stderr).splitlines()), end="", flush=True)
        check(f"registry import {' '.join(arguments)} exits with 0", done.returncode == 0)
        return done.stdout.splitlines()

    def take_over():
        """The commands of the documentation: look, record, look again."""
        before = [requests(name) for name in ("e2e-m", "e2e-t", "e2e-u")]
        planned = registry()
        check("without --apply nothing is recorded", planned[-1].startswith("nothing was recorded") and before == [requests(name) for name in ("e2e-m", "e2e-t", "e2e-u")])
        check("--apply records what was announced", registry("--apply") == planned[:-1] + ["recorded"])
        check("once more, there is nothing left", registry() == ["nothing to record"])

    def again(name):
        """An agent that the import made again gets what only an administrator can give."""
        stage.former.append(stage.tokens[name])
        check(f"{name} is known again, and suspended", json.loads(stage.a2p("inspect", name, "--json"))["status"] == "suspended")
        stage.a2p("update", name, "--owner", "e2e", "--profile", stage.profile(name), "--policy", stage.policy())
        stage.tokens[name] = stage.a2p("rotate-token", name)
        stage.a2p("reactivate", name)

    def identity(name):
        return json.loads(stage.a2p("inspect", name, "--json"))["id"]

    database = os.environ | {"A2P_DATABASE": "e2e"}
    say("--- the database is restored from a backup, and GitLab has gone on since")
    run("scripts/database.sh", "backup", str(stage.dir / "backup.dump"), env=database)
    stage.tokens["carol"] = stage.a2p("create", "--name", "carol", "--owner", "e2e", "--profile", stage.profile("carol"), "--policy", stage.policy())
    carol, keys = identity("carol"), {name: secrets.token_hex(16) for name in ("e2e-t", "e2e-u")}
    receipts = {"e2e-t": ask("e2e-t", keys["e2e-t"]), "e2e-u": ask("e2e-u", keys["e2e-u"], "carol")}
    check("alice and carol have a request each", {r[0] for r in receipts.values()} == {202}, receipts)
    stage.owner.merge(merge_requests_of("e2e-t")[0])
    stage.reaches("cache.e2e-t", "ready")
    larger = {"parameters": {"memory_mib": 64}}
    stage.submit("alice", "PUT", f"{path}/cache.e2e-m", larger)
    writes = stage.writes()
    check("the server stops with 0", stage.stop() == 0)
    former = re.search(r"the former one is (\S+),", run("scripts/database.sh", "restore", str(stage.dir / "backup.dump"), env=database))[1]
    run("scripts/database.sh", "drop", former)
    check("the database knows nothing of them", requests("e2e-t") == requests("e2e-u") == [])
    take_over()
    check("carol has the id that GitLab knows", identity("carol") == carol)
    stage.start()
    check("the key used after the backup gets the same receipt", ask("e2e-t", keys["e2e-t"]) == receipts["e2e-t"], receipts["e2e-t"])
    stage.reaches("cache.e2e-t", "ready", 90)
    check("her open change is still the only one", stage.outcome("alice", "PUT", f"{path}/cache.e2e-m", larger) == "change_in_progress")
    check("carol's former token is refused", stage.call("carol", "GET", path)[0] == 401)
    again("carol")
    check("carol's key gets the same receipt", ask("e2e-u", keys["e2e-u"], "carol") == receipts["e2e-u"], receipts["e2e-u"])
    one("e2e-t", "restored")
    one("e2e-u", "restored")
    check("GitLab got nothing twice", stage.writes() == writes, (writes, stage.writes()))

    say("--- GitLab is made again from a backup of main: no merge request is left")
    kept = living("e2e-t")
    run("scripts/gitlab.sh", "backup", str(stage.dir / "main.bundle"))
    check("the server stops with 0", stage.stop() == 0)
    stage.retire(stage.project["id"])
    run("scripts/gitlab.sh", "push", env=os.environ | {"GITLAB_MAIN": str(stage.dir / "main.bundle")})
    stage.project = stage.api("GET", f"projects/root%2F{PROJECT}")
    stage.owner = Owner(stage.api, stage.project["id"])
    run("scripts/gitlab.sh", "argocd")
    check("main of the new project is applied", stage.owner.wait_for_main(pushed=True) == "success")
    stage.followed()
    stage.config["gitlab"] |= {"project_id": stage.project["id"], "username": f"a2p-server-{stage.project['id']}"}
    config.write_text(json.dumps(stage.config))
    run("scripts/a2p.sh", "setup", env=database | {"A2P_SERVE_DIR": str(stage.dir)})
    check("nothing is asked for there", stage.writes() == (0, 0), stage.writes())
    take_over()
    stage.start()
    check("the key still gets its receipt", ask("e2e-t", keys["e2e-t"]) == receipts["e2e-t"])
    for name in "e2e-m", "e2e-t":
        stage.reaches(f"cache.{name}", "ready", 90)
    until("the lost change does not block another", lambda s: s == 202, lambda: stage.call("alice", "PUT", f"{path}/cache.e2e-m", larger)[0], 60, 5)
    check("carol's request ended with its merge request", status("e2e-u") == [("rejected", "merge_request_gone")], status("e2e-u"))

    say("--- the database is lost as well, without a backup: main is all there is")
    alice = identity("alice")
    stage.owner.merge(max(merge_requests_of("e2e-m")), squash=True)  # another commit than the server's
    stage.reaches("cache.e2e-m", "ready")
    check("the server stops with 0", stage.stop() == 0)
    run("scripts/database.sh", "drop", "e2e")
    run("scripts/database.sh", "create", "e2e")
    take_over()
    check("alice has the id that main knows", identity("alice") == alice)
    again("alice")
    stage.start()
    for name in "e2e-m", "e2e-t":
        stage.reaches(f"cache.{name}", "ready", 90)
    check("alice has the parameters of main", stage.capacity("cache.e2e-m")["parameters"] == larger["parameters"], stage.capacity("cache.e2e-m"))
    check("nothing was restarted meanwhile", living("e2e-t") == kept, kept)

    for name in "e2e-m", "e2e-t":
        stage.owner.merge(stage.submit("alice", "POST", f"{path}/cache.{name}/release"))
    for name in "e2e-m", "e2e-t":
        stage.reaches(f"cache.{name}", "released")
    stage.stop()
    stage.config["gitlab"]["url"] = gitlab
    config.write_text(json.dumps(stage.config))
    stage.start()
    relay.server.shutdown()


def observe(stage):
    """a2p knows what became of a Capacity when nobody asks, says how old that is, and never guesses."""
    x, y, a, g = "cache.e2e-x", "cache.e2e-y", "namespace.e2e-a", "gitlab-group.e2e-g"

    def seen(identity):
        """The living or the last Capacity in the database, which costs no read: its phase, its events, its latest request."""
        kind, name = identity.split(".")
        return sql(f"""
            SELECT row_to_json(r) FROM (
              SELECT c.uid, c.phase, c.reason, c.observation->'conditions' AS conditions, extract(epoch FROM now() - c.observed_at) AS age, c.observation_error AS error,
                     (SELECT row_to_json(q) FROM (SELECT status, reason, pipeline_id FROM request WHERE capacity_uid = c.uid ORDER BY created_at DESC LIMIT 1) q) AS request,
                     (SELECT coalesce(json_agg(json_build_array(e.type, coalesce(e.new_state, ''), coalesce(e.data->>'reason', ''), e.source) ORDER BY e.id), '[]')
                        FROM event e WHERE e.capacity_uid = c.uid AND e.category NOT IN ('intent', 'gitlab_write')) AS events
                FROM capacity c WHERE c.kind = '{kind}' AND c.name = '{name}' ORDER BY c.created_at DESC LIMIT 1) r""")

    def phases(identity, since=0):
        return [new for kind, new, *_ in seen(identity)["events"][since:] if kind == "capacity.phase_changed"]

    def recorded(identity, phase, limit=300):
        """Waits without a read of the API."""
        history = until(f"{identity} is recorded as {phase}", lambda p: p == phase, lambda: seen(identity)["phase"], limit)
        say(f"ok  {identity} is recorded as {phase}, nobody asked: {' -> '.join(history)}")

    def concluded(identity, status, reason=None):
        until(f"the request for {identity} is {status}", lambda r: (r["status"], r["reason"]) == (status, reason), lambda: seen(identity)["request"], 120)
        say(f"ok  the request for {identity} is {status} ({reason})")

    relay = Relay(stage.config["gitlab"]["url"])
    stage.restart(gitlab={"url": relay.url})

    say("--- ready, and nobody asks")
    numbers = [stage.submit("alice", "POST", "/capacities", body) for body in (
        cache("e2e-x"), cache("e2e-y", 16), {"kind": "namespace", "name": "e2e-a", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}},
        {"kind": "gitlab-group", "name": "e2e-g", "parameters": {"description": "Data team"}})]
    recorded(x, "requested")
    stage.owner.merge(numbers[0])
    recorded(x, "ready")
    concluded(x, "succeeded")
    done = phases(x)
    check(f"its history is whole: {done}", done[0] == "requested" and "provisioning" in done and done[-1] == "ready", done)

    say("--- agents that wait cost GitLab nothing")
    for _ in range(3):  # an observation in between is no reason to fail
        before, start = relay.calls, time.monotonic()
        with ThreadPoolExecutor(20) as pool:
            got = list(pool.map(lambda n: stage.capacity(x)["phase"], range(200)))
        used = relay.calls - before
        if used < 20:
            break
    check(f"200 reads in {time.monotonic() - start:.1f} s, and {used} calls to GitLab meanwhile", set(got) == {"ready"} and used < 20, got)

    say("--- degraded, and back, and nobody asks")
    events = len(seen(x)["events"])
    kubectl("create", "quota", "none", "-n", "a2p-cache-e2e-x", "--hard=pods=0")
    kubectl("delete", "pods", "--all", "-n", "a2p-cache-e2e-x", "--timeout=120s")
    until("it is not ready any more", lambda p: p != "ready", lambda: seen(x)["phase"], 150)
    kubectl("delete", "quota", "none", "-n", "a2p-cache-e2e-x")
    recorded(x, "ready", 600)
    done = phases(x, events)
    check(f"both ways are recorded: {done}", len(done) >= 2 and done[-1] == "ready", done)

    say("--- Terraform makes a part")
    with refusing("/resourcequotas", "CREATE", "object.metadata.namespace == 'a2p-ns-e2e-a'"):
        stage.owner.merge(numbers[2])
        recorded(a, "failed")
        concluded(a, "failed", "partially_applied")
        check("the pipeline is recorded", seen(a)["request"]["pipeline_id"] in {
            p["id"] for p in stage.api("GET", f"projects/{stage.project['id']}/pipelines?ref=main&status=failed")}, seen(a))
    stage.owner.wait_for_main()
    stage.owner.apply_again()
    recorded(a, "ready")
    concluded(a, "succeeded")

    say("--- a group that Crossplane cannot make")
    taken = stage.api("POST", "groups", {"name": "a2p-group-e2e-g", "path": "a2p-group-e2e-g"})["id"]
    try:
        stage.owner.merge(numbers[3])
        recorded(g, "degraded")
        check("a merge is no success", seen(g)["request"]["status"] == "merged", seen(g))
        check("Crossplane says why", any("taken" in c["message"] for c in seen(g)["conditions"]), seen(g)["conditions"])
    finally:
        stage.api("DELETE", f"groups/{taken}")

    say("--- Argo CD does not run when the owner merges")
    controller = ("statefulset/argocd-application-controller", "-n", "argocd")
    number = stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": {"memory_mib": 64}})
    kubectl("scale", *controller, "--replicas=0")
    try:
        kubectl("wait", "--for=delete", "pod", "-l", "app.kubernetes.io/name=argocd-application-controller", "-n", "argocd", "--timeout=120s")
        stage.owner.merge(number)
        until("the merge is recorded", lambda s: s == "merged", lambda: seen(x)["request"]["status"], 60)
        until("it is not reported as ready", lambda p: p in ("provisioning", "reconciling"), lambda: seen(x)["phase"], 60)
        time.sleep(30)
        still = seen(x)
        check(f"half a minute later neither: {still['phase']}", still["phase"] != "ready" and still["request"]["status"] == "merged", still)
    finally:
        kubectl("scale", *controller, "--replicas=1")
        kubectl("rollout", "status", *controller, "--timeout=180s")
    recorded(x, "ready")
    concluded(x, "succeeded")
    recorded(g, "ready", 600)
    concluded(g, "succeeded")

    say("--- the owner changes main by hand")
    stage.owner.correct("platform/a2p-caches/e2e-x.json", "64", "48")
    until("alice sees the owner's parameters", lambda m: m == 48, lambda: stage.capacity(x)["parameters"]["memory_mib"], 120)
    check("the history says that it was not a request", [k for k, *_ in seen(x)["events"]].count("desired_state.changed") == 1, seen(x)["events"])
    stage.reaches(x, "ready")

    say("--- one of two servers is killed")
    before = {i: len(seen(i)["events"]) for i in (x, a, g)}
    with stage.second():
        time.sleep(5)
        stage.server.kill()
        stage.server.wait()
        start = time.monotonic()
        until("the other one observes everything", lambda late: not late, lambda: [i for i in (x, a, g) if seen(i)["age"] > time.monotonic() - start], 150, 1)
        say(f"ok  the other one has observed everything after {time.monotonic() - start:.0f} s")
        stage.start()
    check("nothing is recorded twice", before == {i: len(seen(i)["events"]) for i in (x, a, g)}, before)

    say("--- Kubernetes cannot be reached")
    kubernetes = stage.config["kubernetes"]["url"]
    stage.restart(503, kubernetes={"url": "https://127.0.0.1:1"})
    systems = json.loads(request("GET", f"{stage.url}/readyz", {}, context=stage.trust)[1])
    check("the server serves, and says which system is away", systems == {"database": "ok", "gitlab": "ok", "kubernetes": "unavailable"}, systems)
    stage.reaches(x, "unknown (kubernetes_unavailable)", 120)
    check("the desired state is still known", stage.capacity(x)["parameters"]["memory_mib"] == 48)
    stage.restart(kubernetes={"url": kubernetes})
    stage.reaches(x, "ready", 120)

    say("--- GitLab does not answer for longer than what was seen stays true")
    last, before = stage.capacity(x), len(seen(x)["events"])
    relay.down = True
    time.sleep(60)
    now = stage.capacity(x)
    check(f"after a minute alice still has the last state, of {now['observed_at']}", now["phase"] == "ready" and seen(x)["error"] == "upstream_unavailable", now)
    check("a request is refused, and not recorded", stage.outcome("alice", "POST", "/capacities", cache("e2e-z")) == "upstream_unavailable")
    waited = until("it is said to be too old", lambda p: p == "unknown (observation_stale)", lambda: stage.phase(x), 200)
    old = stage.capacity(x)
    check(f"what was seen stays, with its time: {waited}", (old["parameters"], old["resources"]) == (last["parameters"], last["resources"])
          and {c["status"] for c in old["conditions"]} == {"Unknown"}, old)
    relay.down = False
    start = time.monotonic()
    stage.reaches(x, "ready", 75)
    check(f"it is back after {time.monotonic() - start:.0f} s, and the history has no gap that was not one", len(seen(x)["events"]) == before, seen(x)["events"][before:])

    say("--- a file taken off main by hand, and releases")
    stage.owner.close(numbers[1])
    recorded(y, "rejected")
    file = urllib.parse.quote("platform/a2p-caches/e2e-x.json", safe="")
    stage.api("DELETE", f"projects/{stage.project['id']}/repository/files/{file}", {"branch": "main", "commit_message": "chore: by hand"})
    recorded(x, "released")
    for identity in (a, g):
        stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{identity}/release"))
    for identity in (a, g):
        recorded(identity, "released")
        concluded(identity, "succeeded")


def attribution(stage):
    """Who asked, who allowed it, who decided and what became of it: from the records alone, long after."""
    n, g, x, larger = "namespace.e2e-n", "gitlab-group.e2e-g", "cache.e2e-w", {"cpu_millicores": 500, "memory_mib": 512, "pods": 6}
    wanted = {n: {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, g: {"description": "Data team"}, x: {"memory_mib": 32}}
    changed = {n: larger, g: {"description": "Data people"}, x: {"memory_mib": 64}}
    owner = {n: "alice", g: "bob", x: "alice"}

    def lines(command, *arguments, **options):
        return [json.loads(line) for line in stage.a2p(*arguments, "--json", command=command, **options).splitlines()]

    def show(identity):
        """Every Capacity that had this id, as `a2p capacity show` gives it."""
        return lines("capacity", "show", identity)

    def settles(phase, limit=600):
        """Until all three are recorded in this phase, with their last request concluded."""
        def now():
            found = {c["id"]: (c.get("phase"), c["requests"][-1]["status"]) for i in wanted for c in show(i)[:1]}
            return {i: f"{p}, {s}" for i, (p, s) in found.items() if (p, s) != (phase, "succeeded")}
        until(f"all three are {phase}", lambda left: not left, now, limit, 3)
        say(f"ok  all three are {phase}")

    def history(agent, identity, query=""):
        return stage.call(agent, "GET", f"/capacities/{identity}/history{query}")

    def everything():
        """All that can be asked, without what a new observation changes."""
        shown = {i: [{k: v for k, v in c.items() if k != "observed_at"} for c in show(i)] for i in wanted}
        return {"show": shown, "audit": lines("audit", "--limit", "100000"),
                "alice": {i: history("alice", i)[2] for i in (n, x)}}

    def same(what, before):
        now = everything()
        # What an administrator did since, and only that, comes after.
        now["audit"] = now["audit"][:len(before["audit"])]
        check(f"{what}: {len(before['audit'])} events, and the answers are the same", now == before, [k for k in now if now[k] != before[k]])

    ids = {name: json.loads(stage.a2p("inspect", name, "--json"))["id"] for name in ("alice", "bob")}

    say("--- two agents create")
    for i in wanted:
        kind, name = i.split(".")
        stage.owner.merge(stage.submit(owner[i], "POST", "/capacities", {"kind": kind, "name": name, "parameters": wanted[i]}))
    settles("ready")

    say("--- each sees its own, and learns nothing of the other's")
    for agent, other in ("alice", g), ("bob", n):
        invented = other.split(".")[0] + ".e2e-0"
        for what in "", "/history":
            answers = [stage.call(agent, "GET", f"/capacities/{i}{what}")[2].replace(i, "") for i in (other, invented)]
            check(f"{agent}: {other}{what} is like one that never was", "not_found" in answers[0] and answers[0] == answers[1], answers)
        listed = {c["id"] for c in stage.call(agent, "GET", "/capacities")[1]["capacities"]}
        check(f"{agent} lists {', '.join(sorted(listed))}", listed == {i for i in wanted if owner[i] == agent}, listed)
    check("the administrator sees all", {c["id"]: c["agent_id"] for c in lines("capacity", "list")} == {i: ids[owner[i]] for i in wanted})
    for command in ("capacity", "list"), ("audit",):
        stage.a2p(*command[1:], command=command[0], database="server.url", code=1)
    say("ok  the server's connection is refused for these commands")

    say("--- another policy, another token, another name, and then they change")
    stage.a2p("update", "alice", "--policy", stage.policy(max_open_changes=7))
    stage.former.append(stage.tokens["alice"])
    stage.tokens["alice"] = stage.a2p("rotate-token", "alice")
    stage.a2p("update", "alice", "--name", "anna")
    for i in wanted:
        stage.owner.merge(stage.submit(owner[i], "PUT", f"/capacities/{i}", {"parameters": changed[i]}))
    settles("ready")

    say("--- somebody changes the cluster by hand")
    kubectl("patch", "resourcequota", "capacity", "-n", "a2p-ns-e2e-n", "--type=merge", "--patch", '{"spec":{"hard":{"pods":"40"}}}')
    until("it is recorded", lambda p: p == "drifted", lambda: show(n)[0]["phase"], 150)
    stage.owner.wait_for_main()
    stage.owner.apply_again()
    settles("ready")

    say("--- bob is revoked, and all is released")
    stage.a2p("revoke", "bob")
    check("bob is refused", history("bob", g)[0] == 401)
    numbers = [stage.submit("alice", "POST", f"/capacities/{i}/release") for i in (n, x)]
    asked = re.search(r"recorded (req-\w+),", stage.a2p("release", g, command="capacity"))[1]
    check("a second one is refused while it is open", asked in stage.a2p("release", g, command="capacity", code=1))
    until("a server submits the administrator's request", bool, lambda: show(g)[0]["requests"][-1].get("merge_request"), 60, 1)
    for number in [*numbers, show(g)[0]["requests"][-1]["merge_request"]]:
        stage.owner.merge(number)
    settles("released")
    check("nothing is left in the cluster", (get("namespace", "a2p-ns-e2e-n"), get("namespace", "a2p-cache-e2e-w"), get(GROUPS, "a2p-group-e2e-g", "gitlab-groups")) == (None,) * 3)

    say("--- the eleven questions, from `a2p capacity show` alone")
    merged_by = stage.api("GET", "user")["username"]
    for i in wanted:
        [c] = show(i)
        first, second, third = c["requests"]
        reached = {e["new_state"]: e["at"] for e in reversed(c["events"]) if e["type"] == "capacity.phase_changed"}
        answers = {
            "who created it": (first["action"], first["actor_type"], first["actor_id"], c["agent_id"]) == ("create", "agent", ids[owner[i]], ids[owner[i]]),
            "what was requested": first["parameters"] == wanted[i],
            "which policy allowed it": bool(first["policy"]["kinds"]) and first["policy"].get("max_open_changes") != 7 and (second["policy"].get("max_open_changes") == 7) == (owner[i] == "alice"),
            "which merge request": all(r["merge_request"] and r["merged_sha"] and r["decided_by"] == merged_by for r in c["requests"]),
            "who changed it": (second["action"], second["actor_id"]) == ("change", ids[owner[i]]),
            "which parameters": (second["previous_parameters"], second["parameters"]) == (wanted[i], changed[i]),
            "when it was provisioned": first["created_at"] < first["decided_at"] < reached["ready"] and (("pipeline_id" in first) == (i == n)),
            "when it was ready": "ready" in reached,
            "whether it drifted": ("drifted" in reached) == (i == n),
            "who released it": (third["action"], third["actor_type"], third["actor_id"]) == (("release", "administrator", "operator") if i == g else ("release", "agent", ids["alice"])),
            "whether the removal succeeded": (third["status"], c["phase"], bool(c["ended_at"])) == ("succeeded", "released", True),
        }
        check(f"{i}: {', '.join(answers)}", all(answers.values()), [q for q, right in answers.items() if not right])
        for r in c["requests"]:
            commit = stage.api("GET", f"projects/{stage.project['id']}/repository/commits/{r['merged_sha']}")
            on_main = {b["name"] for b in stage.api("GET", f"projects/{stage.project['id']}/repository/commits/{r['merged_sha']}/refs?type=branch")}
            check(f"{i}: the commit of its {r['action']} is on main, and names {commit['author_name']}", "main" in on_main and r["id"] in commit["message"] and commit["author_name"] == (
                r["actor_id"] if r["actor_type"] == "administrator" else "anna" if owner[i] == "alice" and r != first else owner[i]), commit)
        check(f"{i}: each of its {len(c['events'])} events says who, when and from where", all(e["actor_id"] and e["at"] and e["source"] for e in c["events"]))
    sources = {e["source"] for i in wanted for e in show(i)[0]["events"] if e["category"] == "provider_observation"}
    check(f"the providers were read in {', '.join(sorted(sources))}", len(sources) > 1)

    say("--- what the administrator did")
    for agent, acts in ("anna", {"agent.created", "agent.updated", "policy.changed", "credential.created", "credential.revoked"}), ("bob", {"agent.created", "agent.revoked"}):
        done = [e for e in lines("audit", "--agent", agent, "--limit", "100000") if e["category"] == "administration"]
        check(f"{agent}: {', '.join(e['type'] for e in done)}", acts <= {e["type"] for e in done} and {(e["actor_type"], e["actor_id"], e["recorded_by"]) for e in done} == {("administrator", "operator", "operator")}, done)
    # An observation has no request; whatever was asked for has one, and an actor.
    intents = lines("audit", "--type", "request.accepted", "--limit", "100000")
    mine = [e for e in intents if e["request_id"] in {r["id"] for i in wanted for r in show(i)[0]["requests"]}]
    check("nine requests, of three actors", len(mine) == 9 and {e["actor_id"] for e in mine} == {*ids.values(), "operator"}, mine)

    say("--- alice reads hers over HTTP")
    status, answer, text = history("alice", n)
    past = answer["history"]
    check("three requests, the newest first", [r["action"] for r in past["requests"]] == ["release", "change", "create"], text)
    pages, before = [], ""
    while True:
        page = history("alice", n, f"?limit=5{before}")[1]["history"]
        pages += page["events"]
        if "next" not in page:
            break
        before = f"&before={page['next']}"
    check(f"its {len(pages)} events, in pages of 5, are those of the administrator", [e["id"] for e in reversed(pages)] == [
        e["id"] for e in show(n)[0]["events"] if e["category"] != "administration"])
    check("she does not learn who decided", merged_by not in {v for r in past["requests"] for v in r.values() if isinstance(v, str)} and "decided_by" not in text)

    say("--- after a restart")
    before = everything()
    check("the server stops with 0", stage.stop() == 0)
    stage.start()
    same("restarted", before)

    say("--- after a backup and a restore")
    database = os.environ | {"A2P_DATABASE": "e2e"}
    run("scripts/database.sh", "backup", str(stage.dir / "history.dump"), env=database)
    check("the server stops with 0", stage.stop() == 0)
    former = re.search(r"the former one is (\S+),", run("scripts/database.sh", "restore", str(stage.dir / "history.dump"), env=database))[1]
    run("scripts/database.sh", "drop", former)
    stage.start()
    same("restored", before)

    say("--- the name goes to another agent")
    stage.tokens["carol"] = stage.a2p("create", "--name", "carol", "--owner", "e2e", "--profile", stage.profile("carol"), "--policy", stage.policy())
    stage.owner.close(stage.submit("carol", "POST", "/capacities", cache("e2e-w")))
    until("the administrator sees both", lambda s: s == [("anna", "succeeded"), ("carol", "rejected")],
          lambda: [(c["agent"], c["requests"][-1]["status"]) for c in show(x)], 60)
    check("alice still reads only hers, carol only hers", (history("alice", x)[2] == before["alice"][x],
          [r["action"] for r in history("carol", x)[1]["history"]["requests"]]) == (True, ["create"]))


ATTACHMENT = "a2p.chussenot.github.io/attachment"
CAPABILITY = "io.github.chussenot.platform.capacity"
# Prints what is wrong with answers, each with the name of its $def of docs/ucp/<version>/capacity.json. No schema is fetched.
VALIDATOR = """
import json, sys
from pathlib import Path
from jsonschema import Draft202012Validator
from referencing import Registry
from referencing.jsonschema import DRAFT202012
files = [*Path("internal/ucp/testdata/ucp-v2026-08-25").rglob("*.json"), *Path("docs/ucp").glob("*/capacity.json"), Path("docs/catalog/v1/catalog.json")]
schemas = [json.loads(file.read_text()) for file in files]
registry = Registry().with_resources((schema["$id"], DRAFT202012.create_resource(schema)) for schema in schemas)
for name, answer in json.load(sys.stdin):
    ref = f"https://chussenot.github.io/a2p/{sys.argv[1]}#/$defs/{name}"
    validator = Draft202012Validator({"$ref": ref}, registry=registry, format_checker=Draft202012Validator.FORMAT_CHECKER)
    for error in validator.iter_errors(answer):
        print(f"{name}: {error.json_path}: {error.message}")
"""


def placements(stage):
    """What an operator offers, and in which places. A policy opens it, the file has what it meant when it was asked for, and no later configuration
    changes what exists. Argo CD installs nothing from a file that a2p would not have written."""
    of, config, path = Redis(), stage.dir / "config.json", "/capacities"
    charts, = {line.split()[2] for name, lines in get("configmap", "a2p-applications", "argocd")["data"].items() if name.startswith("parent.a2p-placement-local") for line in lines.splitlines()}
    places = [{"name": name, "provider": "kubernetes", "environment": "development", "argocd": {"project": project, "repository": SOURCE, "revision": charts}}
              for name, project in (("local-b", "a2p-local-b"), ("local", "default"))]
    tiny = {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b", "local"], "description": "64 MiB, 256 MiB of storage",
            "settings": {"memory_mib": 64, "storage_mib": 256}}
    attaching = {"kind": "attachment", "module": "argocd", "placements": ["local-b"], "description": "For services of local-b", "settings": {}}
    far, near, new, late, x = "redis.e2e-far", "redis.e2e-near", "redis.e2e-new", "redis.e2e-late", "attachment.e2e-att"

    def offers(places, offerings, status=200):
        stage.config |= {"placements": places, "offerings": offerings}
        stage.restart(status)

    def wanted(identity, **parameters):
        kind, name = identity.split(".")
        return {"kind": kind, "name": name, "parameters": parameters or {"plan": "tiny"}}

    def made(agent, identity, placement, memory):
        """It is ready, and all that says where and how has the placement, and what the offering meant when it was asked for."""
        name = identity.split(".")[1]
        stage.reaches(identity, "ready", agent=agent)
        shown = [json.loads(line) for line in stage.a2p("show", identity, "--json", command="capacity").splitlines()][-1]
        application = get("application", f"a2p-redis-{name}", "argocd")
        check("its chart is that of a commit", application["spec"]["source"]["targetRevision"] == charts, application["spec"]["source"])
        found = (shown["placement"], shown["module"], shown["format"], application["metadata"]["annotations"][TRACKING], application["spec"]["project"],
                 application["spec"]["source"]["helm"]["valuesObject"])
        check(f"{identity} is in {placement}, with {memory} MiB, and its file has its id", found == (
            placement, "argocd", 2, f"a2p-placement-{placement}:argoproj.io/Application:argocd/a2p-redis-{name}", {"local": "default"}.get(placement, f"a2p-{placement}"),
            {"uid": shown["uid"], "name": name, "owner": shown["agent_id"], "plan": "tiny", "memoryMiB": memory, "storageMiB": 256}), found)
        volume = get("persistentvolumeclaim", "data-redis-0", of.namespace(name))["spec"]["resources"]["requests"]["storage"]
        runs = of.admin(name, "CONFIG", "GET", "maxmemory").split()[-1], volume
        check("what runs has these numbers", runs == (str(memory << 20), "256Mi"), runs)

    def delivers(what):
        """The Secret of the attachment opens its service."""
        data = secret("a2p-ns-e2e-p", "a2p-att-cache")
        said = shell(of.namespace("e2e-far"), "redis-0", of.LOGIN, data["host"], data["username"], "PING", typed=data["password"])
        check(f"{what}: the Secret opens the redis", said.endswith("PONG"), said.replace(data["password"], "..."))
        return data["rotation"]

    say("--- an offering is for those whose policy names it")
    offers(places, [tiny, attaching])
    stage.declares("alice", VERSIONS[1], placements=["local", "local-b"], kinds={"namespace": {}, "redis": {"values": {"plan": ["small", "tiny"]}}, "attachment": {}})
    stage.declares("bob", VERSIONS[1], kinds={"redis": {}})
    writes, kinds = stage.writes(), {agent: stage.call(agent, "GET", "/kinds")[2] for agent in ("alice", "bob")}
    check("alice reads what it is, bob does not, and nobody reads where", tiny["description"] in kinds["alice"] and "tiny" not in kinds["bob"] and
          "local-b" not in kinds["alice"] + kinds["bob"], kinds)
    status, answer, text = stage.call("bob", "POST", path, wanted(near))
    check("bob, whose policy does not name it, gets limit_exceeded, and does not read where", status == 200 and answer["messages"][0]["code"] == "limit_exceeded" and "local-b" not in text, text)
    found = stage.outcome("alice", "POST", path, wanted(far, plan="tiny", placement="local"))
    check("no agent chooses the place", found == "invalid_parameters", found)
    check("nothing was written", stage.writes() == writes, stage.writes())
    stage.declares("bob", VERSIONS[1], kinds={"redis": {"values": {"plan": ["tiny"]}}})

    say("--- the same offering is made where each of them may have it")
    stage.owner.merge(stage.submit("alice", "POST", path, wanted("namespace.e2e-p", cpu_millicores=500, memory_mib=512, pods=5)))
    for agent, identity, file in ("alice", far, "capacity/argocd/local-b/redis/e2e-far.json"), ("bob", near, "capacity/argocd/local/redis/e2e-near.json"):
        number = stage.submit(agent, "POST", path, wanted(identity))
        files = [f["new_path"] for f in stage.diff(number)]
        check(f"the merge request has the file {file} alone", files == [file], files)
        stage.owner.merge(number)
    made("alice", far, "local-b", 64)
    made("bob", near, "local", 64)
    check("a name is one, whatever the place", stage.outcome("bob", "POST", path, wanted(far)) == "name_unavailable")
    stage.reaches("namespace.e2e-p", "ready")
    number = stage.submit("alice", "POST", path, wanted(x, service=far, namespace="e2e-p", alias="cache", rotation=1))
    files = [f["new_path"] for f in stage.diff(number)]
    check("an attachment goes where its service is", files == ["capacity/argocd/local-b/attachment/e2e-att.json"], files)
    stage.owner.merge(number)
    stage.reaches(x, "ready")
    check("its project lets the chart do its work", delivers("made") == "1")

    say("--- a file that a2p would not have written")
    there = get("application", "a2p-redis-e2e-far", "argocd")
    there = {"apiVersion": there["apiVersion"], "kind": there["kind"], "spec": there["spec"],
             "metadata": {"name": there["metadata"]["name"], "namespace": "argocd", "annotations": {k: there["metadata"]["annotations"][k] for k in (OWNER, TRACKING)}}}

    def tried(change, name="a2p-redis-e2e-none", parent="a2p-placement-local-b"):
        """What the cluster says of the Application with one change, as Argo CD would apply it. Nothing is made."""
        forged = json.loads(json.dumps(there))
        forged["metadata"]["name"] = name
        forged["metadata"]["annotations"][TRACKING] = f"{parent}:argoproj.io/Application:argocd/{name}"
        forged["spec"]["source"]["helm"]["valuesObject"]["name"] = "e2e-none"
        change(forged, forged["spec"], forged["spec"]["source"], forged["spec"]["source"]["helm"]["valuesObject"])
        return applied(forged)

    def applied(forged):
        forged["metadata"]["annotations"].setdefault(APPLIED, json.dumps(forged, separators=(",", ":")))
        exists = get("application", forged["metadata"]["name"], "argocd")
        if exists:
            forged["metadata"]["resourceVersion"] = exists["metadata"]["resourceVersion"]
        done = subprocess.run(["kubectl", "--context", CONTEXT, "replace" if exists else "create", "--dry-run=server", "-f", "-"], input=json.dumps(forged), text=True, capture_output=True)
        refusal = re.search(r"ValidatingAdmissionPolicy 'a2p-application' with binding 'a2p-application' denied request: (.*)", done.stderr)
        return "accepted" if done.returncode == 0 else refusal[1] if refusal else done.stderr  # with 0 it is a warning
    check("one that differs by its name alone is accepted", tried(lambda *_: None) == "accepted", tried(lambda *_: None))
    written = {}
    for file in sorted(Path("internal/capacity/testdata/files/platform").glob("a2p-*/*.json")):
        one = json.loads(file.read_text())
        if one["kind"] == "Application":
            one["metadata"]["annotations"][TRACKING] = f"{file.parent.name}:argoproj.io/Application:argocd/{one['metadata']['name']}"
            written[str(file)] = applied(one)
    refused = {file: said for file, said in written.items() if said != "accepted"}
    check(f"so are the {len(written)} that a2p writes for the plans of the code", len(written) > 20 and not refused, refused)
    listed, value, member = "are not listed for this placement", "a value that a2p does not give", "a member that a2p does not write"
    for what, (message, change) in {
        "another project": (listed, lambda a, spec, source, values: spec.update(project="default")),
        "a branch": (listed, lambda a, spec, source, values: source.update(targetRevision="a2p/redis/e2e-far")),
        "the newest chart": (listed, lambda a, spec, source, values: source.update(targetRevision="main")),
        "another repository": (listed, lambda a, spec, source, values: source.update(repoURL="https://example.com/a2p.git")),
        "a chart of the platform": (listed, lambda a, spec, source, values: source.update(path="platform/gitlab")),
        "a second source": (member, lambda a, spec, source, values: spec.update(sources=[source])),
        "a parameter of Helm": (member, lambda a, spec, source, values: source["helm"].update(parameters=[{"name": "image", "value": "example.com/x"}])),
        "a rule to ignore differences": (member, lambda a, spec, source, values: spec.update(ignoreDifferences=[{"kind": "Secret", "jsonPointers": ["/data"]}])),
        "an option of the synchronization": (member, lambda a, spec, source, values: spec["syncPolicy"].update(syncOptions=["Replace=true"])),
        "a finalizer that keeps it": (member, lambda a, spec, source, values: a["metadata"].update(finalizers=["resources-finalizer.argocd.argoproj.io", "example.com/keep"])),
        "an annotation for Argo CD": (member, lambda a, spec, source, values: a["metadata"]["annotations"].update({"argocd.argoproj.io/sync-options": "Force=true"})),
        "another image": (value, lambda a, spec, source, values: values.update(image="example.com/x")),
        "a line more in a value": (value, lambda a, spec, source, values: values.update(plan="tiny\n  x: y")),
        "an object as a value": (value, lambda a, spec, source, values: values.update(plan={"x": "y"})),
        "the name of another": (value, lambda a, spec, source, values: values.update(name="e2e-near")),
        "another cluster": ("is for this cluster", lambda a, spec, source, values: spec.update(destination={"server": "https://example.com"})),
        "another namespace": ("is for this cluster", lambda a, spec, source, values: spec["destination"].update(namespace="kube-system")),
        "an operation": ("has no operation and no status", lambda a, spec, source, values: a.update(operation={"sync": {"revision": "a2p/redis/e2e-far"}})),
    }.items():
        said = tried(change)
        check(f"with {what} it is refused: {said}", message in said, said)
    # What is there would change by a server-side apply, which leaves the note of what was applied before as it is.
    forged = get("application", there["metadata"]["name"], "argocd")
    forged["metadata"]["annotations"]["argocd.argoproj.io/sync-options"] = "ServerSideApply=true"
    forged["operation"] = {"sync": {"revision": "a2p/redis/e2e-far"}}
    said = applied(forged)
    check(f"with an operation that a server-side apply brings it is refused: {said}", member in said, said)
    forged = json.loads(json.dumps(there))
    values = forged["spec"]["source"]["helm"]["valuesObject"]
    values["uid"] = values["uid"][:-1] + ("0" if values["uid"][-1] != "0" else "1")
    said = applied(forged)
    check(f"with another uid it is refused: {said}", "is the file of another Capacity" in said, said)
    for what, name, parent in ("one of the platform", "a2p-groups", "a2p-placement-local-b"), ("one of another placement", "a2p-redis-e2e-near", "a2p-placement-local-b"), \
            ("one that nobody delivers", "a2p-redis-e2e-none", ""), ("one of an unknown parent", "a2p-redis-e2e-none", "a2p-none"):
        said = tried(lambda *_: None, name, parent)
        check(f"{what} is refused: {said}", "is not one of an agent, or it is that of another placement" in said, said)
    forged = json.loads(json.dumps(there))
    # It says that the root of the platform delivers it, whose Applications are not looked at: Argo CD writes over that.
    forged["metadata"] = {"name": "a2p-redis-e2e-forged", "namespace": "argocd",
                          "annotations": {OWNER: there["metadata"]["annotations"][OWNER], TRACKING: "platform:argoproj.io/Application:argocd/a2p-redis-e2e-forged"}}
    forged["spec"]["source"]["helm"]["valuesObject"] |= {"name": "e2e-forged", "image": "example.com/x"}
    file = f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote('capacity/argocd/local-b/redis/e2e-forged.json', safe='')}"
    stage.api("POST", file, {"branch": "main", "content": json.dumps(forged, indent=2), "commit_message": "feat: by hand"})

    def said_of_it():
        operation = get("application", "a2p-placement-local-b", "argocd")["status"].get("operationState", {})
        return [r.get("message", "") for r in operation.get("syncResult", {}).get("resources", []) if r["name"] == "a2p-redis-e2e-forged"]
    said = until("Argo CD cannot apply the one that was merged", lambda s: any(value in m for m in s), said_of_it, 180)[-1]
    check(f"it was merged, and nothing is there: {said[0][-120:]}", get("application", "a2p-redis-e2e-forged", "argocd") is None and get("namespace", "a2p-redis-e2e-forged") is None)
    stage.reaches(far, "ready")
    stage.api("DELETE", file, {"branch": "main", "commit_message": "revert: by hand"})

    say("--- the offering means something else, and one waits for its delivery meanwhile")
    direct, relay = stage.config["gitlab"]["url"], Relay(stage.config["gitlab"]["url"])
    stage.restart(gitlab={"url": relay.url})
    relay.breaks("before", "/repository/commits", "e2e-late", lambda: setattr(relay, "down", True))
    found = stage.outcome("alice", "POST", path, wanted(late))
    check("GitLab goes away once it is accepted", found == "outcome_unknown", found)
    larger = tiny | {"settings": tiny["settings"] | {"memory_mib": 96}}
    offers(places, [larger, attaching], status=503)
    relay.down = False
    stage.owner.merge(stage.submit("alice", "POST", path, wanted(new)))
    made("alice", new, "local-b", 96)
    made("alice", far, "local-b", 64)
    made("bob", near, "local", 64)

    say("--- it is offered no more")
    offers(places, [])
    for agent, body in ("alice", wanted("redis.e2e-more")), ("bob", wanted("redis.e2e-more")):
        found = stage.outcome(agent, "POST", path, body)
        check(f"{agent} gets nothing new: {found}", found == "invalid_parameters", found)
    number = until("the one that waited is submitted", bool, lambda: [m["iid"] for m in stage.api("GET", f"projects/{stage.project['id']}/merge_requests?state=opened&per_page=100")
                                                                      if m["source_branch"].startswith("a2p/redis/e2e-late/")], 150)[-1][0]
    stage.owner.merge(number)
    made("alice", late, "local-b", 64)
    stage.owner.merge(stage.submit("alice", "PUT", f"{path}/{x}", {"parameters": {"service": far, "namespace": "e2e-p", "alias": "cache", "rotation": 2}}))
    stage.reaches(x, "ready")
    check("what exists can still be changed", delivers("rotated") == "2")

    say("--- a place that has Capacities cannot be taken away")
    check("the server stops with 0", stage.stop() == 0)
    config.write_text(json.dumps(stage.config | {"placements": []}))
    done = subprocess.run([stage.binary, "serve", "--config", str(config)], text=True, capture_output=True, timeout=60)
    check("without it the server does not start, and says why", done.returncode != 0 and
          "living Capacities that are in the placement local-b, which the configuration does not have: 4" in done.stderr, (done.returncode, done.stderr))

    say("--- the database is lost: main is all there is")
    config.write_text(json.dumps(stage.config))
    alive = {far: ("alice", 64), near: ("bob", 64), new: ("alice", 96), late: ("alice", 64), x: ("alice", 0)}

    def recorded():  # a file of format 1 has no id: the namespace gets another one
        return sql("SELECT json_agg(json_build_array(kind, name, CASE WHEN format > 1 THEN uid END, module, format, placement) ORDER BY kind, name) FROM capacity WHERE ended_at IS NULL")
    before = recorded()
    run("scripts/database.sh", "drop", "e2e")
    run("scripts/database.sh", "create", "e2e")
    done = subprocess.run([stage.tool, "registry", "import", "--config", str(config), "--database", str(stage.database / "admin.url"), "--apply"], text=True, capture_output=True)
    check("the import finds each with its place, and with the id that its file has", done.returncode == 0 and recorded() == before, (done.stdout + done.stderr, before, recorded()))
    for agent, policy in {"alice": {"namespace": {}, "redis": {}, "attachment": {}}, "bob": {"redis": {}}}.items():
        stage.former.append(stage.tokens[agent])
        stage.a2p("update", agent, "--owner", "e2e", "--profile", stage.profile(agent), "--policy", stage.policy(kinds=policy))
        stage.tokens[agent] = stage.a2p("rotate-token", agent)
        stage.a2p("reactivate", agent)
    stage.start()
    for identity, (agent, memory) in alive.items():
        if memory:
            made(agent, identity, "local" if identity == near else "local-b", memory)

    say("--- and each can be released, though no policy names the plan or the place any more")
    released(stage, ("alice", x))
    released(stage, *((agent, identity) for identity, (agent, memory) in alive.items() if memory), ("alice", "namespace.e2e-p"))
    offers([], [])
    say("ok  the place is taken away once nothing is in it")
    stage.restart(gitlab={"url": direct})
    relay.server.shutdown()


# What a Prometheus does with platform/alerts/ (docs/how-to/answer-an-alert.md).
class Alerts:
    """A Prometheus on this machine with the rules of platform/alerts/. It reads the servers in the cluster every 5 seconds, through the API of Kubernetes."""

    def __init__(self, directory):
        directory.mkdir()
        config = json.loads(kubectl("config", "view", "--raw", "--minify", "-o", "json"))
        cluster, user = config["clusters"][0]["cluster"], config["users"][0]["user"]
        tls = {}
        for name, value in ("ca", cluster["certificate-authority-data"]), ("cert", user["client-certificate-data"]), ("key", user["client-key-data"]):
            (directory / name).write_bytes(base64.b64decode(value))
            (directory / name).chmod(0o600)
            tls[f"{name}_file"] = str(directory / name)
        named = "__meta_kubernetes_pod_container_port_name", "__meta_kubernetes_pod_label_app", "__meta_kubernetes_pod_name"
        (directory / "prometheus.yml").write_text(json.dumps({
            "global": {"scrape_interval": "5s", "scrape_timeout": "5s", "evaluation_interval": "5s"}, "rule_files": [str(Path("platform/alerts/a2p.yaml").resolve())],
            "scrape_configs": [{"job_name": "a2p", "scheme": "https", "tls_config": tls,
                                "kubernetes_sd_configs": [{"role": "pod", "api_server": cluster["server"], "tls_config": tls, "namespaces": {"names": ["a2p"]}}],
                                "relabel_configs": [
                                    {"action": "keep", "source_labels": named[:2], "regex": "metrics;a2p-server"},
                                    {"source_labels": named[2:], "target_label": "instance"},
                                    {"source_labels": named[2:], "target_label": "__metrics_path__", "replacement": "/api/v1/namespaces/a2p/pods/$1:9090/proxy/metrics"},
                                    {"target_label": "__address__", "replacement": cluster["server"].removeprefix("https://")}]}]}))
        port, = free_ports(1)
        self.url, self.since = f"http://127.0.0.1:{port}", time.monotonic()
        with (directory / "log").open("w") as log:
            self.server = subprocess.Popen([Path(run("mise", "which", "promtool")).with_name("prometheus"), f"--config.file={directory}/prometheus.yml", f"--storage.tsdb.path={directory}/data",
                                            f"--web.listen-address=127.0.0.1:{port}"], stderr=log, stdout=log)

    def query(self, expression):
        """The labels and the value of each result."""
        try:
            status, text, _ = request("GET", f"{self.url}/api/v1/query?query={urllib.parse.quote(expression)}", {})
        except OSError:
            return []  # it starts
        if status != 200:
            raise AssertionError(f"{expression}: {status} {text}")
        return [(r["metric"], float(r["value"][1])) for r in json.loads(text)["data"]["result"]]

    def firing(self, expression='ALERTS{alertstate="firing"}'):
        return sorted({labels["alertname"] for labels, _ in self.query(expression)})

    def fires(self, *names, limit=300, meanwhile=lambda: None):
        until(f"{', '.join(names)}", lambda now: now == sorted(names), lambda: (meanwhile(), self.firing())[1], limit, 5)
        say(f"ok  {' and '.join(names)} fires")

    @contextlib.contextmanager
    def only(self, *names):
        """What happens until its end has these alerts, and no other. Then they are over."""
        began = time.monotonic()
        yield
        until("no alert is left", lambda now: not now, self.firing, 420, 5)
        fired = self.firing(f'count_over_time(ALERTS{{alertstate="firing"}}[{int(time.monotonic() - began)}s])')
        check(f"it fired {', '.join(names) or 'nothing'}, and nothing else", fired == sorted(names), fired)


class Load:
    """Agents at work: two read all the time, two ask for caches. What was not answered is repeated with its key."""

    def __init__(self, stage, prefix):
        self.stage, self.prefix, self.over, self.tries, self.accepted = stage, prefix, threading.Event(), {}, {}
        self.workers = ThreadPoolExecutor(4)

    def __enter__(self):
        self.done = [self.workers.submit(work, agent) for work in (self.read, self.write) for agent in ("alice", "bob")]
        return self

    def __exit__(self, kind, *_):
        self.over.set()
        self.workers.shutdown()
        for done in self.done if not kind else ():
            done.result()

    def tried(self, who, call):
        """One attempt, with its time. One without an answer is a failure, and so is a 5xx but for `outcome_unknown`: that request is recorded."""
        began = time.monotonic()
        try:
            status, answer, _ = call()
            code = answer.get("code", "")
            if status in (502, 503) and not self.stage.heard.headers["Retry-After"]:
                code += " without a time to try again"
        except OSError as error:
            status, answer = 0, {}
            code = str(error)
        self.tries.setdefault(who, []).append((began, 0 < status < 500 or answer.get("code") == "outcome_unknown", f"{status} {code}"))
        return self.tries[who][-1]

    def read(self, agent):
        while not self.over.wait(0.1):
            self.tried(f"{agent} reads", lambda: self.stage.call(agent, "GET", "/capacities"))

    def write(self, agent):
        waiting, name, n = {}, None, 0
        while not self.over.wait(1):
            if not name:
                name, key, n = f"{self.prefix}-{agent}-{n}", secrets.token_hex(16), n + 1
            _, answered, what = self.tried(f"{agent} writes", lambda: self.stage.call(agent, "POST", "/capacities", cache(name), key))
            if what.startswith("202"):
                self.accepted[name], name = (agent, key), None
            elif answered or what.startswith("0 "):
                # One that a dead server had in its hands takes a while, and holds up no other.
                waiting[name], name = key, None
        waiting |= {name: key} if name else {}
        end = time.monotonic() + 180
        while waiting:
            for name in list(waiting):
                if self.stage.call(agent, "POST", "/capacities", cache(name), waiting[name])[0] == 202:
                    self.accepted[name] = agent, waiting.pop(name)
            if time.monotonic() > end:
                raise AssertionError(f"no receipt for {sorted(waiting)}")
            time.sleep(1)

    def interrupted(self, whose="", after=0):
        """The longest time without an answer, in seconds, and what failed: from the beginning of an attempt that failed to that of the next one
        that was answered. An attempt that was under way when the server died, at `after`, had one until then."""
        longest, failed = 0, []
        for who, tries in self.tries.items():
            since = None
            for began, answered, what in tries if who.endswith(whose) else ():
                if not answered:
                    since = since or max(began, after)
                    failed.append(f"{who}: {what}")
                elif since:
                    longest, since = max(longest, began - since), None
            longest = max(longest, time.monotonic() - since if since else 0)
        return longest, failed

    def kept(self):
        """Each key has one request and one merge request, and its receipt again. Then the owner closes them all."""
        there = {}
        for page in range(1, 20):
            found = self.stage.api("GET", f"projects/{self.stage.project['id']}/merge_requests?state=opened&per_page=100&page={page}")
            for one in found:
                there.setdefault(one["source_branch"].split("/")[2], []).append(one["iid"])
            if len(found) < 100:
                break
        known = sql(f"SELECT json_object_agg(name, numbers) FROM (SELECT c.name, json_agg(r.merge_request) AS numbers FROM request r JOIN capacity c ON c.uid = r.capacity_uid "
                    f"WHERE c.name LIKE '{self.prefix}-%' GROUP BY c.name) n")
        there = {name: numbers for name, numbers in there.items() if name.startswith(f"{self.prefix}-")}
        check(f"{len(self.accepted)} keys: each has one request, and one merge request", sorted(there) == sorted(self.accepted) and there == known and all(len(n) == 1 for n in there.values()),
              (sorted(self.accepted), there, known))
        for name, (agent, key) in list(self.accepted.items())[::10]:
            status, answer, text = self.stage.call(agent, "POST", "/capacities", cache(name), key)
            check(f"the key of {name} gets its receipt again", status == 202 and answer["receipt"]["change"]["number"] == there[name][0], text)
        for (number,) in there.values():
            self.stage.api("PUT", f"projects/{self.stage.project['id']}/merge_requests/{number}", {"state_event": "close"})
        until("the servers have seen that they are closed", lambda n: n == 0,
              lambda: sql(f"SELECT count(*) FROM capacity WHERE ended_at IS NULL AND name LIKE '{self.prefix}-%'"), 180, 3)


def servers():
    """The pods of a2p that serve, by their names."""
    return {p["metadata"]["name"]: p for p in json.loads(kubectl("get", "pods", "-n", "a2p", "-l", "app=a2p-server", "-o", "json"))["items"]
            if "deletionTimestamp" not in p["metadata"] and any(c["type"] == "Ready" and c["status"] == "True" for c in p["status"].get("conditions", []))}


def by_hand(cronjob, namespace):
    """What a job says that a schedule makes, now."""
    name = f"{cronjob}-e2e"
    kubectl("delete", "job", name, "-n", namespace, "--ignore-not-found")
    kubectl("create", "job", name, f"--from=cronjob/{cronjob}", "-n", namespace)
    ended = until(f"the job {name} ends", bool, lambda: [c["type"] for c in get("job", name, namespace)["status"].get("conditions", []) if c["type"] in ("Complete", "Failed")], 300)[-1]
    said = kubectl("logs", f"job/{name}", "-n", namespace)
    check(f"the job of {cronjob} succeeded", ended == ["Complete"], said)
    kubectl("delete", "job", name, "-n", namespace)
    return said


@contextlib.contextmanager
def in_the_cluster(stage):
    """The two servers of platform/a2p-server/ are those of the run: on its database, and through a relay to GitLab, for agents whose profiles are on
    this machine. Gives the relay, and a function that gives them another configuration. Stage.put_back gives them what they had."""
    check("the server stops with 0", stage.stop() == 0)
    gateway = next(a for a in run("docker", "network", "inspect", "kind", "--format", "{{range .IPAM.Config}}{{.Gateway}} {{end}}").split() if "." in a)
    config = f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote('platform/a2p-server/config.json', safe='')}"

    def configured(**changes):
        """As an operator does it: a commit, which Argo CD delivers."""
        now = json.loads(stage.api.status("GET", f"{config}/raw?ref=pipelines")[1])
        for name, change in changes.items():
            now[name] = now[name] | change if isinstance(change, dict) else change
        stage.api("PUT", config, {"branch": "pipelines", "content": json.dumps(now, indent=2), "commit_message": "chore: the configuration of the run [skip ci]"})
        commit = stage.api("GET", f"projects/{stage.project['id']}/repository/branches/pipelines")["commit"]["id"]
        delivered(commit)

    # The authority of the profiles' certificate, which the platform gives the servers.
    run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "2", "-subj", "/CN=e2e", "-addext", f"subjectAltName=IP:{gateway}",
        "-addext", "keyUsage=critical,digitalSignature,keyCertSign", "-keyout", str(stage.dir / "profiles.key"), "-out", str(stage.dir / "profiles.crt"))
    kubectl("create", "configmap", "a2p-authorities", "-n", "a2p", f"--from-file={stage.dir}/profiles.crt")
    kubectl("label", "configmap", "a2p-authorities", "-n", "a2p", "a2p-e2e=true")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(stage.dir / "profiles.crt", stage.dir / "profiles.key")
    profiles = http.server.ThreadingHTTPServer((gateway, 0), stage.profiles.RequestHandlerClass)
    profiles.socket = context.wrap_socket(profiles.socket, server_side=True)
    threading.Thread(target=profiles.serve_forever, daemon=True).start()
    relay = Relay(stage.api.url, gateway)
    for_cluster = os.environ | {"A2P_DATABASE": "e2e"}
    say(f"    {run('scripts/a2p.sh', 'cluster', env=for_cluster)}")
    before = stage.url, stage.trust, stage.profiles_at
    stage.url = f"https://{urllib.parse.urlsplit(stage.api.url).hostname}:30443"
    stage.trust = ssl.create_default_context(cadata=secret("a2p", "a2p-certificate")["tls.crt"])
    stage.profiles_at = f"{gateway}:{profiles.server_port}"
    try:
        yield relay, configured
    except BaseException:
        print(kubectl("logs", "-n", "a2p", "-l", "app=a2p-server", "--tail=15"), file=sys.stderr)
        raise
    finally:
        kubectl("scale", "deployment", "a2p-server", "-n", "a2p", "--replicas=0")  # the database of the run goes
        stage.url, stage.trust, stage.profiles_at = before
        relay.server.shutdown()
        profiles.shutdown()
    stage.start()


def operation(stage):
    """a2p in the cluster, as an operator has it: two servers, of which one is killed while agents work, alerts that fire on their cause and on nothing else, a
    credential that is renewed under load, a chart that reaches Capacities step by step and goes back, GitLab away for longer than ten minutes, and a
    database that is lost after the nightly copy."""
    path, for_cluster, V1 = "/capacities", os.environ | {"A2P_DATABASE": "e2e"}, VERSIONS[1]
    lines = get("configmap", "a2p-applications", "argocd")["data"]["parent.a2p-placement-local-b"].splitlines()
    charts, = {line.split()[2] for line in lines}
    places = [{"name": name, "provider": "kubernetes", "environment": "development", "argocd": {"project": project, "repository": SOURCE, "revision": charts}}
              for name, project in (("local-b", "a2p-local-b"), ("local", "default"))]
    tiny = {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b"], "description": "64 MiB", "settings": {"memory_mib": 64, "storage_mib": 256}}
    offerings = [tiny, {"kind": "attachment", "module": "argocd", "placements": ["local-b"], "settings": {}},
                 {"kind": "namespace", "module": "terraform", "placements": ["local"], "settings": {"root_module": 1}}]
    redis = {f"redis.e2e-r{n}": agent for n, agent in ((1, "alice"), (2, "alice"), (3, "bob"))}
    attachments = {f"attachment.e2e-a{n}": {"service": f"redis.e2e-r{n}", "namespace": "e2e-n", "alias": f"cache{n}", "rotation": 1} for n in (1, 2)}
    watched, earlier = [], len(stage.keys)

    def ready(*identities):
        for identity in identities:
            stage.reaches(identity, "ready", agent=redis.get(identity, "alice"), limit=420)

    with in_the_cluster(stage) as (relay, configured), contextlib.ExitStack() as ends:
        pods = Pods(stage.dir / "pods", "a2p")
        ends.callback(pods.close)
        configured(gitlab={"url": relay.url}, placements=places, offerings=offerings)
        alerts = Alerts(stage.dir / "prometheus")
        ends.callback(alerts.server.terminate)
        both = until("two servers serve", lambda s: len(s) == 2, lambda: sorted(servers()), 180)[-1]
        opened = {"redis": {"values": {"plan": ["tiny"]}}, "cache": {}, "namespace": {}, "attachment": {}}
        for agent in "alice", "bob":
            stage.declares(agent, V1, placements=["local", "local-b"], max_open_changes=1000, kinds=opened)

        say("--- what the servers in the cluster make")
        for number in [stage.submit(agent, "POST", path, {"kind": "redis", "name": identity.split(".")[1], "parameters": {"plan": "tiny"}}) for identity, agent in redis.items()] + \
                [stage.submit("alice", "POST", path, namespace("e2e-n"))]:
            stage.owner.merge(number)
        ready(*redis, "namespace.e2e-n")
        for identity, parameters in attachments.items():
            stage.owner.merge(stage.submit("alice", "POST", path, {"kind": "attachment", "name": identity.split(".")[1], "parameters": parameters}))
        ready(*attachments)
        numbers = "\n".join(kubectl("get", "--raw", f"/api/v1/namespaces/a2p/pods/{pod}:9090/proxy/metrics") for pod in both)
        names = {"alice", "bob", "e2e-", *sql("SELECT json_agg(id) FROM agent"), *sql("SELECT json_agg(uid) FROM capacity"), *sql("SELECT json_agg(id) FROM request")}
        check(f"none of {len(names)} names and ids is in the metrics", "a2p_capacities{" in numbers and not [n for n in names if n in numbers])
        check("agents get no metrics", request("GET", f"{stage.url}/metrics", {}, context=stage.trust)[0] == 404)

        say("--- one of two servers is killed while agents work")
        with alerts.only():
            with Load(stage, "e2e-k") as load:
                time.sleep(20)
                check("nothing fails before", load.interrupted() == (0, []), load.interrupted())
                victim = servers()[both[0]]
                container = victim["status"]["containerStatuses"][0]["containerID"].removeprefix("containerd://")
                node = kubectl("get", "nodes", "-o", "name").strip().removeprefix("node/")
                process = run("docker", "exec", node, "crictl", "inspect", "--output", "go-template", "--template", "{{.info.pid}}", container)
                killed = time.monotonic()
                run("docker", "exec", node, "kill", "-9", process)  # not by Kubernetes, which would tell it first and send it nothing new
                until("it is there again", lambda n: n == 1, lambda: servers().get(both[0], {"status": {"containerStatuses": [{"restartCount": 0}]}})["status"]["containerStatuses"][0]["restartCount"], 120, 1)
                time.sleep(10)
            longest, failed = load.interrupted(after=killed)
            check(f"{sum(map(len, load.tries.values()))} calls, {len(failed)} without an answer, for {longest:.1f} s at most", longest <= 5, (longest, failed))
            load.kept()
            oldest = max(value for _, value in alerts.query("max_over_time(max(a2p_observation_age_seconds)[5m:5s])"))
            check(f"no Capacity was observed later than a minute after the lease of the dead server: {oldest:.0f} s", oldest <= 180, oldest)

            say("--- another configuration, which replaces both servers while agents work")
            with Load(stage, "e2e-c") as load:
                configured(offerings=[tiny | {"description": "64 MiB, 256 MiB of storage"}, *offerings[1:]])
                until("the former ones are gone", lambda s: len(s) == 2 and not set(s) & set(both), lambda: sorted(servers()), 180)
                time.sleep(10)
            check(f"{sum(map(len, load.tries.values()))} calls, and each has its answer", load.interrupted() == (0, []), load.interrupted())
            load.kept()

        say("--- the token for GitLab is renewed while agents work")
        with alerts.only("A2pCredentialEnds"):
            former = secret("a2p", "a2p-gitlab")
            # As if it had been made 27 days ago.
            kubectl("patch", "secret", "a2p-gitlab", "-n", "a2p", "--type=merge", "-p", json.dumps({"stringData": {"expires": f"{datetime.now(timezone.utc) + timedelta(days=3):%F}"}}))
            alerts.fires("A2pCredentialEnds")
            with Load(stage, "e2e-t") as load:
                time.sleep(5)
                by_hand("a2p-renew", "a2p")
                now = secret("a2p", "a2p-gitlab")
                ends_in = datetime.fromisoformat(now["expires"] + "T00:00:00+00:00") - datetime.now(timezone.utc)
                check("it has another one, for a month", now["token"] != former["token"] and ends_in > timedelta(days=28), (now["expires"], now["id"]))
                check("GitLab refuses the former one", GitLab(stage.api.url, former["token"]).status("GET", "personal_access_tokens/self")[0] == 401)
                renewed = time.monotonic()
                until("a request is accepted again", bool, lambda: any(began > renewed and what.startswith("202") for began, _, what in list(load.tries["alice writes"])), 180, 1)
                time.sleep(30)
            watched += [former["token"], now["token"]]
            check("agents read all the time", load.interrupted("reads") == (0, []), load.interrupted("reads"))
            longest, failed = load.interrupted("writes")
            check(f"{len(failed)} new requests were refused, for {longest:.0f} s at most", longest <= 120 and {f.split(": ")[1] for f in failed} <= {"502 upstream_refused", "503 upstream_unavailable"}, (longest, failed))
            load.kept()

        say("--- another chart")
        with alerts.only():
            began = sql("SELECT to_json(now())")

            def running():
                return {identity: get("pod", "redis-0", f"a2p-redis-{identity.split('.')[1]}")["metadata"]["uid"] for identity in redis}

            def versions():
                return [get("application", f"a2p-{prefix}-{identity.split('.')[1]}", "argocd")["spec"]["source"]["targetRevision"] for prefix, them in (("redis", redis), ("att", attachments)) for identity in them]

            def rolls(kind, version, *options):
                said = run("scripts/rollout.sh", "local-b", kind, "--to", version, *options)
                stage.owner.merge(int(re.search(r"merge request !(\d+)", said)[1]))
                rolled = [f"{kind}.{name}" for name in re.findall(r"^- ([a-z0-9-]+),", said, re.M)]
                ready(*rolled)
                return rolled
            made = running()
            stage.owner.correct("platform/redis/templates/redis.yaml", "    metadata:\n      labels:\n        app.kubernetes.io/name: redis\n",
                                "    metadata:\n      annotations:\n        a2p.chussenot.github.io/e2e: \"2\"\n      labels:\n        app.kubernetes.io/name: redis\n")
            newer = stage.main()
            line, = lines
            stage.owner.correct("platform/a2p/applications.yaml", line, f"|\n    {line}\n    {line.replace(charts, newer)}")
            until("the platform lists it", bool, lambda: newer in get("configmap", "a2p-applications", "argocd")["data"]["parent.a2p-placement-local-b"], 300)
            stage.followed()
            check("a chart that changed on main changes no Capacity", running() == made and set(versions()) == {charts})
            check("it reaches one", rolls("redis", newer, "--first", "1") + rolls("attachment", newer, "--first", "1") == ["redis.e2e-r1", "attachment.e2e-a1"])
            first = running()
            check("the pods of the others are those of before", [i for i in redis if first[i] != made[i]] == ["redis.e2e-r1"], (made, first))
            for identity in attachments:
                attachments[identity]["rotation"] = 2
                stage.owner.merge(stage.submit("alice", "PUT", f"{path}/{identity}", {"parameters": attachments[identity]}))
            ready(*attachments)
            check("a change that an agent asks for keeps the version", versions() == [newer, charts, charts, newer, charts], versions())
            check("it reaches the rest", rolls("redis", newer) + rolls("attachment", newer) == ["redis.e2e-r2", "redis.e2e-r3", "attachment.e2e-a2"] and set(versions()) == {newer}, versions())
            rest = running()
            check("the first one goes on", rest["redis.e2e-r1"] == first["redis.e2e-r1"] and rest["redis.e2e-r2"] != first["redis.e2e-r2"] and rest["redis.e2e-r3"] != first["redis.e2e-r3"], (first, rest))
            check("all go back", len(rolls("redis", charts) + rolls("attachment", charts)) == 5 and set(versions()) == {charts}, versions())
            phases = sql(f"SELECT json_agg(DISTINCT e.new_state) FROM event e JOIN capacity c ON c.uid = e.capacity_uid WHERE e.type = 'capacity.phase_changed' AND c.kind IN ('redis', 'attachment') AND e.at > '{began}'")
            check(f"meanwhile they were {', '.join(phases)}", "ready" in phases and not {"failed", "degraded", "drifted"} & set(phases), phases)
            say("\n".join(f"    {line}" for line in run("scripts/rollout.sh", "local-b").splitlines()))

        say("--- GitLab is away for longer than ten minutes")
        with alerts.only("A2pDeliveryStandsStill", "A2pObservationStandsStill"):
            key, waits = secrets.token_hex(16), secrets.token_hex(16)
            receipt = stage.call("alice", "POST", path, cache("e2e-v"), key)
            relay.breaks("before", "/repository/commits", "e2e-w", lambda: setattr(relay, "down", True))
            check("it goes while a request is accepted", receipt[0] == 202 and stage.outcome("alice", "POST", path, cache("e2e-w"), waits) == "outcome_unknown")
            gone, seen = time.monotonic(), set()
            time.sleep(10)

            def meanwhile():
                refused = stage.call("bob", "POST", path, cache("e2e-x"))
                seen.add((refused[0], refused[1].get("code"), stage.call("alice", "GET", path)[0], stage.call("bob", "GET", f"{path}/redis.e2e-r3")[0], stage.call("alice", "POST", path, cache("e2e-v"), key)[2] == receipt[2],
                          *(request("GET", f"{stage.url}/{end}", {}, context=stage.trust)[0] for end in ("servez", "readyz")), len(servers())))
            alerts.fires("A2pDeliveryStandsStill", "A2pObservationStandsStill", limit=900, meanwhile=meanwhile)
            check(f"for {(time.monotonic() - gone) / 60:.0f} minutes agents list, inspect and get their receipts, new requests get 503, and both servers serve", time.monotonic() - gone > 600 and
                  seen == {(503, "upstream_unavailable", 200, 200, True, 200, 503, 2)}, seen)
            relay.down = False
            until("what waited is delivered", lambda s: s == 202, lambda: stage.call("alice", "POST", path, cache("e2e-w"), waits)[0], 120, 3)
            check("the nightly pipeline looked at each", {j["status"] for j in stage.owner.scheduled().values()} == {"success"})
            ready("namespace.e2e-n")
        for name in "e2e-v", "e2e-w":
            stage.owner.close(next(m["iid"] for m in stage.api("GET", f"projects/{stage.project['id']}/merge_requests?state=opened&per_page=100") if f"/{name}/" in m["source_branch"]))

        say("--- the cluster is silent, and somebody revokes the token for GitLab")
        with alerts.only("A2pCannotSee", "A2pCredentialIsRefused", "A2pObservationStandsStill"):
            configured(kubernetes={"url": "https://127.0.0.1:1"})
            for identity, agent in redis.items():
                stage.reaches(identity, "unknown (kubernetes_unavailable)", agent=agent)
            stage.api("DELETE", f"personal_access_tokens/{secret('a2p', 'a2p-gitlab')['id']}")
            alerts.fires("A2pCannotSee", "A2pCredentialIsRefused", "A2pObservationStandsStill", limit=900)
            said = run("scripts/a2p.sh", "cluster", env=for_cluster)
            check("only this one is made again", [line.split(":")[0] for line in said.splitlines() if "a new" in line] == ["a2p-gitlab"], said)
            watched.append(secret("a2p", "a2p-gitlab")["token"])
            configured(kubernetes={"url": "https://kubernetes.default.svc"})
            ready(*redis)

        say("--- no runner takes the job of a Capacity")
        with alerts.only("A2pCapacityIsStuck"):
            with stage.owner.paused():
                stage.owner.merge(stage.submit("alice", "POST", path, namespace("e2e-m")))
                stage.reaches("namespace.e2e-m", "provisioning")
                # As if it had begun an hour ago: the rest of the platform would have waited with it.
                kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "psql", "-U", "postgres", "-d", "e2e", "-q", "-v", "ON_ERROR_STOP=1", "-c",
                        "BEGIN; SET LOCAL session_replication_role = replica; UPDATE event SET at = at - interval '61 minutes' WHERE type = 'capacity.phase_changed' "
                        "AND capacity_uid = (SELECT uid FROM capacity WHERE name = 'e2e-m' AND ended_at IS NULL); COMMIT")
                alerts.fires("A2pCapacityIsStuck")
            ready("namespace.e2e-m")

        say("--- the database is lost, after requests that are newer than its nightly copy")
        with alerts.only("A2pGivesNoNumbers"):
            say(f"    {by_hand('a2p-backup', 'a2p-database').strip()}")
            stage.owner.merge(stage.submit("alice", "POST", path, cache("e2e-l")))
            ready("cache.e2e-l")

            def recorded():
                return sql("SELECT json_build_object('agents', (SELECT json_agg(json_build_array(a.id, a.name, a.owner, a.status, a.profile, p.document) ORDER BY a.name) FROM agent a "
                           "JOIN policy p ON p.agent_id = a.id AND p.version = a.policy_version), 'capacities', (SELECT json_agg(json_build_array(c.kind, c.name, a.name, c.module, c.format, c.placement, "
                           "CASE WHEN c.format > 1 THEN c.uid END) ORDER BY c.kind, c.name) FROM capacity c JOIN agent a ON a.id = c.agent_id WHERE c.ended_at IS NULL))")
            before = recorded()
            kubectl("scale", "deployment", "a2p-server", "-n", "a2p", "--replicas=0")
            until("no server is left", lambda n: not n, lambda: kubectl("get", "pods", "-n", "a2p", "-l", "app=a2p-server", "-o", "name"), 120)
            run("scripts/database.sh", "drop", "e2e")
            run("scripts/database.sh", "create", "e2e")
            run("scripts/database.sh", "fetch", str(stage.dir / "nightly.dump"), env=for_cluster)
            empty = re.search(r"the former one is (\S+),", run("scripts/database.sh", "restore", str(stage.dir / "nightly.dump"), env=for_cluster))[1]
            run("scripts/database.sh", "drop", empty)
            check("the copy does not have the newest one", recorded() != before)
            stage.config |= {"placements": places, "offerings": offerings}
            (stage.dir / "config.json").write_text(json.dumps(stage.config))
            say(f"    {run(stage.tool, 'registry', 'import', '--config', str(stage.dir / 'config.json'), '--database', str(stage.database / 'admin.url'), '--apply').splitlines()[-1]}")
            check(f"{len(before['agents'])} agents with their policies, and {len(before['capacities'])} Capacities with their owners, are those of before", recorded() == before, (before, recorded()))
            alerts.fires("A2pGivesNoNumbers", limit=420)
            kubectl("scale", "deployment", "a2p-server", "-n", "a2p", "--replicas=2")
            until("two servers serve", lambda n: n == 2, lambda: len(servers()), 180)
            ready(*redis, *attachments, "cache.e2e-l")

        say("--- an agent has room for one, and asks for two at once")
        stage.declares("bob", V1, placements=["local", "local-b"], kinds={"redis": {}, "cache": {"max_capacities": 1}})
        with ThreadPoolExecutor(2) as pool:
            got = list(pool.map(lambda name: stage.call("bob", "POST", path, cache(name)), ("e2e-y", "e2e-z")))
        found = sorted((status, "" if status == 202 else answer["messages"][0]["code"]) for status, answer, _ in got)
        check("one is accepted", found == [(200, "limit_exceeded"), (202, "")], found)
        stage.owner.close(next(answer["receipt"]["change"]["number"] for status, answer, _ in got if status == 202))

        say("--- each owner releases its own")
        released(stage, *(("alice", identity) for identity in attachments))
        released(stage, *((agent, identity) for identity, agent in redis.items()), *(("alice", identity) for identity in ("namespace.e2e-n", "namespace.e2e-m", "cache.e2e-l")))
        said = pods.everything()
        looked = [*stage.tokens.values(), *stage.keys, *watched, secret("a2p", "a2p-renewer")["token"], *(secret(*where)["url"] for where in (("a2p", "a2p-database"), ("a2p-database", "a2p-migration"), ("a2p-database", "a2p-backup")))]
        check(f"none of {len(looked)} tokens, keys and connection strings is in what the pods say", '"msg":"write"' in said and not [s for s in looked if s in said])
    # They were in the calls of other servers than the one whose log is read at the end.
    stage.former += [*stage.keys[earlier:], *watched]
    del stage.keys[earlier:]


def upgrade(stage):
    """The version before makes a Capacity of each kind. This one goes on with them, and the version before can come back."""
    wanted = {"namespace.e2e-n": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, "gitlab-group.e2e-g": {"description": "Data team"},
              "cache.e2e-c": {"memory_mib": 32}, **{f"{kind}.e2e-s": {"plan": "small"} for kind in ("redis", "postgresql", "mysql", "rabbitmq", "kafka")},
              "attachment.e2e-a": {"service": "redis.e2e-s", "namespace": "e2e-n", "alias": "cache", "rotation": 1}}
    changed = {"namespace.e2e-n": {"cpu_millicores": 500, "memory_mib": 512, "pods": 6}, "gitlab-group.e2e-g": {"description": "Data people"},
               "cache.e2e-c": {"memory_mib": 64}, "attachment.e2e-a": wanted["attachment.e2e-a"] | {"rotation": 2}}

    def lines(command, *arguments):
        return [json.loads(line) for line in stage.a2p(*arguments, "--json", command=command).splitlines()]

    def show(identity):
        return lines("capacity", "show", identity)[0]

    def settle(phase, identities):
        def now():
            found = {i: (c.get("phase"), c["requests"][-1]["status"]) for i in identities for c in [show(i)]}
            return {i: f"{p}, {s}" for i, (p, s) in found.items() if (p, s) != (phase, "succeeded")}
        until(f"all are {phase}", lambda left: not left, now, 900, 3)
        say(f"ok  {len(identities)} are {phase}")

    def everything():
        """All that is recorded and answered, but for the time of the last look."""
        def undated(c):
            return {k: v for k, v in c.items() if k != "observed_at"}
        return {"show": {i: undated(show(i)) for i in wanted}, "audit": lines("audit", "--limit", "100000"),
                "inspected": {i: undated(stage.capacity(i)) for i in wanted}, "history": {i: stage.call("alice", "GET", f"/capacities/{i}/history")[2] for i in wanted},
                "kinds": stage.call("alice", "GET", "/kinds")[2],
                "files": {i: stage.api("GET", f"projects/{stage.project['id']}/repository/tree?ref=main&per_page=100&path={d}") for i, d in enumerate(DIRECTORIES)}}

    def becomes(what, binary):
        """Another version serves. Once it has looked at every Capacity, nothing is recorded and every answer is the same."""
        before = everything()
        check("the server stops with 0", stage.stop() == 0)
        stage.binary, started = str(binary), datetime.now(timezone.utc)
        stage.start()
        until("it has looked at each", lambda left: not left,
              lambda: [i for i in wanted if datetime.fromisoformat(stage.capacity(i)["observed_at"]) < started], 300, 3)
        now = everything()
        check(f"{what}: {len(before['audit'])} events and {len(wanted)} Capacities, and every answer is the same", now == before, [(before[k], now[k]) for k in now if now[k] != before[k]])

    say(f"--- the version before, {FORMER}, makes one of each kind")
    this, former = stage.binary, stage.dir / "a2p-former"
    run("git", "worktree", "add", "--detach", str(stage.dir / "former"), FORMER)
    try:
        run("mise", "exec", "--", "go", "build", "-o", str(former), "./cmd/a2p", cwd=stage.dir / "former", env=os.environ | {"MISE_TRUSTED_CONFIG_PATHS": str(stage.dir)})
    finally:
        run("git", "worktree", "remove", "--force", str(stage.dir / "former"))
    check("the server stops with 0", stage.stop() == 0)
    # It refuses a member of the configuration that it does not know, and goes on with what it made without offerings.
    del stage.config["offerings"], stage.config["metrics_listen"], stage.config["gitlab"]["token_expires_file"]
    (stage.dir / "config.json").write_text(json.dumps(stage.config))
    # The database is the one of that version too, and so are its agents.
    kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "psql", "-U", "postgres", "-d", "e2e", "-q", "-v", "ON_ERROR_STOP=1", "-c",
            "DROP SCHEMA public CASCADE; CREATE SCHEMA public AUTHORIZATION pg_database_owner; GRANT USAGE ON SCHEMA public TO PUBLIC")
    stage.binary = stage.tool = str(former)
    stage.a2p("migrate", command="database")
    for agent in stage.tokens:
        stage.tokens[agent] = stage.a2p("create", "--name", agent, "--owner", "e2e", "--profile", stage.profile(agent), "--policy", stage.policy())
    stage.start()
    stage.declares("alice", VERSIONS[1], kinds={i.split(".")[0]: {} for i in wanted}, max_open_changes=len(wanted))

    def create(*identities):
        for i in identities:
            kind, name = i.split(".")
            stage.owner.merge(stage.submit("alice", "POST", "/capacities", {"kind": kind, "name": name, "parameters": wanted[i]}))
        settle("ready", identities)
    create(*list(wanted)[:-1])
    create(list(wanted)[-1])  # once what it names is there

    say("--- its database is migrated while it serves")
    before, stage.tool = {i: show(i) for i in wanted}, this
    stage.a2p("migrate", command="database")
    now = {i: show(i) for i in wanted}
    made_by = {i: tuple(now[i].pop(member) for member in ("module", "format", "placement")) for i in wanted}
    engines = {"namespace": "terraform", "gitlab-group": "crossplane"}
    check(f"each has the module of its kind, in the only place there was: {made_by}", made_by == {i: (engines.get(i.split(".")[0], "argocd"), 1, "local") for i in wanted})
    check("nothing else has changed", all({**now[i], "observed_at": ""} == {**before[i], "observed_at": ""} for i in wanted), (before, now))
    wanted["cache.e2e-d"] = {"memory_mib": 32}
    create("cache.e2e-d")
    check("the version before goes on, and says nothing of how", (show("cache.e2e-d")["module"], show("cache.e2e-d")["format"]) == ("argocd", 1))

    say("--- this version goes on with them")
    becomes("after the upgrade", this)
    for i, parameters in changed.items():
        stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{i}", {"parameters": parameters}))
    settle("ready", wanted)
    for i in changed:
        stage.executed(i, "succeeded")

    say("--- the version before comes back")
    becomes("after the way back", former)
    stage.owner.merge(stage.submit("alice", "PUT", "/capacities/cache.e2e-c", {"parameters": wanted["cache.e2e-c"]}))
    settle("ready", wanted)

    say("--- and this one releases them")
    becomes("after the second upgrade", this)
    for last in (False, True):  # what an attachment names is released after it
        ending = [i for i in wanted if i.startswith("attachment.") != last]
        for i in ending:
            stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{i}/release"))
        settle("released", ending)


def nonconforming(file, named):
    """What a published file of schemas has against answers, each with the name of its schema there: nothing when all are valid.
    With the pinned jsonschema and the files of the repository, as scripts/ucp_test.sh."""
    pin = os.environ.get("JSONSCHEMA") or re.search(r'"(jsonschema[^"]*)"', Path("mise.toml").read_text())[1]
    return run("uvx", "--quiet", "--with", pin, "python", "-I", "-c", VALIDATOR, file, input=json.dumps(named))


def invalid(version, answers):
    """What the published schemas of a version of the capability have against answers of the server."""
    schemas = {"kinds": "kinds_answer", "capacities": "capacities_answer", "capacity": "capacity_answer", "receipt": "receipt_answer",
               "history": "history_answer", "messages": "outcome", "code": "error"}
    return nonconforming(f"ucp/{version}/capacity.json", [[next(schema for member, schema in schemas.items() if member in answer), answer] for answer in answers])


def negotiated(answer):
    """The version of the capability that the envelope of an answer names."""
    return answer["ucp"]["capabilities"][CAPABILITY][0]["version"]


def secret(namespace, name):
    """The data of a Secret, decoded, or None without one: read with the administrator's access to the cluster, which the server has not."""
    found = get("secret", name, namespace)
    return found and {key: base64.b64decode(value).decode() for key, value in (found.get("data") or {}).items()}


def kube(stage, token, method, path):
    """The status that Kubernetes answers whoever has this token."""
    trust = ssl.create_default_context(cafile=str(stage.dir / "kubernetes-ca.crt"))
    return request(method, stage.config["kubernetes"]["url"] + path, {"Authorization": f"Bearer {token}"}, context=trust)[0]


def synchronized(application):
    """A synchronization of everything, by hand, as Argo CD makes one after a change of the chart: its jobs run. Returns how it ended."""
    def state():
        operation = get("application", application, "argocd")["status"].get("operationState", {})
        return operation.get("startedAt"), operation.get("phase")
    before = state()[0]
    kubectl("patch", "application", application, "-n", "argocd", "--type=merge", "--patch",
            json.dumps({"operation": {"initiatedBy": {"username": "e2e"}, "sync": {"prune": True}}}))
    return until(f"{application} is synchronized again", lambda s: s[0] != before and s[1] in ("Succeeded", "Failed", "Error"), state, 240)[-1][1]


def left(name):
    """What the cluster has of an attachment, but its Application."""
    objects = json.loads(kubectl("get", "secrets,serviceaccounts,roles,rolebindings,jobs", "-A", "-o", "json"))["items"]
    return sorted(f"{o['kind']} {o['metadata']['namespace']}/{o['metadata']['name']}" for o in objects
                  if (o["metadata"].get("annotations") or {}).get(ATTACHMENT) == name)


def admitted(namespace, annotations):
    """What the cluster says of a Secret with these annotations in a namespace. It makes none."""
    done = subprocess.run(["kubectl", "--context", CONTEXT, "create", "--dry-run=server", "-f", "-"], text=True, capture_output=True, input=json.dumps(
        {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "e2e-probe", "namespace": namespace, "annotations": annotations}}))
    return "admitted" if done.returncode == 0 else done.stderr.strip()


def made_again(namespace, owner):
    """What the cluster says of the namespace of a service, as a repair of Argo CD would make it. It makes none."""
    done = subprocess.run(["kubectl", "--context", CONTEXT, "create", "--dry-run=server", "-f", "-"], text=True, capture_output=True, input=json.dumps(
        {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": namespace, "annotations": {OWNER: owner}}}))
    return "admitted" if done.returncode == 0 else done.stderr.strip()


class Pods:
    """What the pods of the namespaces of a prefix are and say, kept while they run: a job that succeeded is deleted with its log."""

    def __init__(self, directory, prefix):
        self.dir, self.prefix, self.followed, self.over = directory, prefix, {}, threading.Event()
        directory.mkdir()
        threading.Thread(target=self.watch, daemon=True).start()

    def watch(self):
        listed = "jsonpath={range .items[*]}{.metadata.namespace} {.metadata.name} {.metadata.uid} {.status.phase}{'\\n'}{end}"
        while not self.over.wait(0.5):
            pods = subprocess.run(["kubectl", "--context", CONTEXT, "get", "pods", "-A", "-o", listed], text=True, capture_output=True).stdout
            for namespace, name, uid, phase in (pod for line in pods.splitlines() if len(pod := line.split()) == 4):
                # The log of a pod that waits for its container cannot be followed yet.
                if namespace.startswith(self.prefix) and uid not in self.followed and phase != "Pending":
                    file = f"{self.dir}/{namespace}.{name}.{uid}"
                    with open(file + ".json", "w") as description:
                        subprocess.run(["kubectl", "--context", CONTEXT, "get", "pod", name, "-n", namespace, "-o", "json"], stdout=description)
                    with open(file + ".log", "w") as log:
                        self.followed[uid] = subprocess.Popen(
                            ["kubectl", "--context", CONTEXT, "logs", "--follow", "--all-containers", "-n", namespace, name], stdout=log, stderr=subprocess.DEVNULL)

    def said(self, pod=""):
        """Every line of the pods whose name begins so."""
        return [line for file in sorted(self.dir.glob(f"*.{pod}*.log")) for line in file.read_text().splitlines()]

    def everything(self):
        return "\n".join(file.read_text() for file in sorted(self.dir.iterdir()))

    def close(self):
        self.over.set()
        for following in self.followed.values():
            following.terminate()


def kept(stage, pods):
    """Where each password of a list is, among all that is kept, as its number in the list and the place: what GitLab got since the
    commit under test, the database, the answers, the logs, the objects of the cluster, and each key of each of its Secrets."""
    project, head = f"projects/{stage.project['id']}", run("git", "rev-parse", "HEAD")
    refs = [branch["name"] for branch in stage.api("GET", f"{project}/repository/branches?per_page=100")]
    places = {f"GitLab, the branch {ref}": stage.api.status("GET", f"{project}/repository/compare?from={head}&to={urllib.parse.quote(ref, safe='')}")[1] for ref in refs}
    for merge_request in stage.api("GET", f"{project}/merge_requests?state=all&per_page=100"):
        notes = stage.api.status("GET", f"{project}/merge_requests/{merge_request['iid']}/notes?per_page=100")[1]
        places[f"GitLab, the merge request {merge_request['iid']}"] = json.dumps(merge_request) + notes
    places["the database"] = kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "pg_dump", "--username=postgres", "--inserts", "e2e")
    places["the answers"] = "\n".join(stage.answers)
    places["the log of the server"] = stage.log.read_text()
    places["the logs and the descriptions of the pods of the services and of their jobs"] = pods.everything()
    for kinds in ("applications.argoproj.io", "pods,jobs", "events"):
        places[f"the cluster, {kinds}"] = kubectl("get", kinds, "-A", "-o", "json")
    for found in json.loads(kubectl("get", "secrets", "-A", "-o", "json"))["items"]:
        name = f"the Secret {found['metadata']['namespace']}/{found['metadata']['name']}"
        places[f"{name}, but its data"] = json.dumps(found["metadata"])
        places |= {f"{name}, the key {key}": base64.b64decode(value).decode(errors="replace") for key, value in (found.get("data") or {}).items()}

    def where(passwords):
        return [(number, place) for number, password in enumerate(passwords) for place, text in places.items() if password in text or password.encode().hex() in text]
    return len(places), where


def shell(namespace, pod, line, *arguments, typed="", limit=("timeout", "10")):
    """What a line of shell says in a pod. No password is in a command line: the line has it from the pod, or reads it on its standard input."""
    # Not `exec 2>&1`: of the commands that close their standard error before they read, one in thirty reads nothing.
    done = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-i", "-n", namespace, pod, "--", *limit, "sh", "-c", f"{{ {line}\n}} 2>&1", "sh", *arguments],
                          input=typed + "\n", text=True, capture_output=True)
    return done.stdout.strip()


@contextlib.contextmanager
def forwarded(namespace, pod, port):
    """The address on this machine that leads to a port of a pod."""
    process = subprocess.Popen(["kubectl", "--context", CONTEXT, "port-forward", "-n", namespace, f"pod/{pod}", f":{port}"], text=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    try:
        yield "127.0.0.1", int(re.match(r"Forwarding from 127.0.0.1:(\d+)", process.stdout.readline())[1])
    finally:
        process.terminate()
        process.wait()


def exactly(connection, size):
    """That many bytes of a connection."""
    found = b""
    while len(found) < size:
        if not (more := connection.recv(size - len(found))):
            raise ConnectionError("closed")
        found += more
    return found


class Service:
    """What `attached` must know of a kind of service: this class says what each member is, and a kind gives it."""
    kind = prefix = ""  # the name of the kind, and what its namespaces have after a2p-
    port = 0
    own = ""  # a user that the service has itself: the attachment of that name must not become it
    administrator = ""  # the user of ADMINISTER, when it is one of `users`
    plan = ""  # what the description of the parameter `plan` says of small
    values = {}  # what the plan small puts into the file of the service, beside its name and its owner
    memory = 0  # the limit of its pod, in MiB
    limits = ()  # what the description of the kind must state
    longest = 0  # the most characters of the name of an attachment to it, when it is fewer than for every kind
    more = {}  # what its Secret has besides that of every kind, as the action `more` of the chart's commands
    url = ""  # the form of the address in the Secret, where it has one
    # Lines of shell, of which "$@" is one of the commands below: as the administrator, in the pod of the service; in the pod of the agent,
    # whose environment is the Secret, as the delivered user; there, with a password typed on standard input, at the host $1 as the user $2;
    # and there, without a password.
    ADMINISTER = USE = LOGIN = ANONYMOUS = ""
    # Commands: write `v`, which answers OK; read it; and one that keeps its connection until it is closed.
    WRITE = READ = HOLD = ()
    unnamed = ""  # how the answer to ANONYMOUS begins, as a pattern
    wrong = ""  # what the answer to a password that the service refuses has, as a pattern
    patience = 10  # how many seconds one of these may take
    client = 32  # the limit of the pod of the agent, in MiB
    # Connects to the port $2 of the address $1 in the pod of the agent, and says `open`, or "Connection refused" when nothing listens. nc says nothing of it.
    CONNECT = 'nc -z -w 3 "$1" "$2" && echo open || wget -T 3 -O /dev/null "http://$1:$2/"'
    elsewhere = ""  # a node that does not answer, for the variable NODE of the chart's commands, where they have it
    pause = 60  # how many seconds it must answer nobody for a job to start and to give up
    outlives = 10  # how many seconds a connection opened with the former password may last once a rotation is delivered
    exists = ""  # what the log of the service has when it refuses to make the user {user} because it exists, where the chart's commands try that

    @property
    def keys(self):
        """The keys of its Secret, in the order of the kind."""
        return ["host", "port", "username", "password", *self.more, "url", "rotation"]

    def namespace(self, name):
        return f"a2p-{self.prefix}-{name}"

    def admin(self, name, *command):
        return shell(self.namespace(name), f"{self.kind}-0", self.ADMINISTER, *command, limit=("timeout", str(self.patience)))

    def password(self, name):
        """The administrator's, where the pod keeps one."""

    def works(self, name):
        """Checks the settings of the plan."""

    def users(self, name):
        """The names of its users."""
        raise NotImplementedError

    def connected(self, name):
        """The names of the users that have a connection."""
        raise NotImplementedError

    def made(self, name, user):
        """Checks the user of an attachment, and that the service's own are as they were."""

    def on_volume(self, name, user, current, every):
        """Checks how the volume has the passwords that work now, and that it has none of all of them in clear."""

    def may(self, name, user, use):
        """Checks what the delivered user may do. `use` runs a command as it does, in the pod of the agent. `v` is still there afterwards."""

    def leaves(self, name, user, use):
        """Leaves in the service, as `use` does, what would run or stand in the way of the jobs that follow."""

    def withstood(self, name, user, login):
        """Checks, after a rotation, that what `leaves` left did neither. `login` types a password."""

    def gone(self, name, user):
        """Checks, once the attachment is released, what became of what its user left in `leaves` and `may`."""

    def trace(self, name, on):
        """Makes the service log all that it can, where it does not. Turned off, returns that log when it is not that of the pod."""

    # Where a login of two steps can be held between them: login(address, user, password) speaks the protocol of the service, stops before
    # the message that proves the password, and then says whether it was let in.
    login = None

    def drop(self, name, user):
        """Drops a user by hand. Returns whether it did."""
        raise NotImplementedError

    def silence(self, name, seconds):
        """Makes the service answer nobody for that long, the administrator included. Returns whether it did."""
        raise NotImplementedError

    def forbid(self, name):
        """Makes the service refuse the administrator the command that gives a user its password, and nothing to the agent. Returns whether it did."""
        raise NotImplementedError

    def allow(self, name):
        """The end of `forbid`, where another start of the pod, which follows, is not enough."""


class Redis(Service):
    kind = prefix = "redis"
    port = 6379
    own = "default"
    administrator = "a2p_admin"
    plan = "small has 64 MiB of memory and 512 MiB of storage"
    values = {"plan": "small", "memoryMiB": 64, "storageMiB": 512}
    memory = 128
    limits = ("Every pod of the cluster can reach its port", "does not encrypt the connection", "the password is the only protection",
              "one pod with one volume and no backup", "reconciling until it starts or the redis is released")
    url = "redis://{user}:{password}@{host}:6379"
    ADMINISTER = 'REDISCLI_AUTH="$(cat /run/a2p/admin-password)" exec redis-cli --user a2p_admin "$@"'
    USE = 'REDISCLI_AUTH="$password" exec redis-cli -h "$host" -p "$port" --user "$username" "$@"'
    LOGIN = 'read -r REDISCLI_AUTH; export REDISCLI_AUTH; host="$1" user="$2"; shift 2; exec redis-cli -h "$host" --user "$user" "$@"'
    ANONYMOUS = 'exec redis-cli -h "$host" PING'
    WRITE, READ, HOLD = ("SET", "k", "v"), ("GET", "k"), ("BLPOP", "e2e-none", "0")
    unnamed, wrong = "NOAUTH", "WRONGPASS"

    def password(self, name):
        return kubectl("exec", "-n", self.namespace(name), "redis-0", "--", "cat", "/run/a2p/admin-password")

    def works(self, name):
        memory = self.admin(name, "CONFIG", "GET", "maxmemory").split() + self.admin(name, "CONFIG", "GET", "maxmemory-policy").split()
        check("CONFIG GET maxmemory answers 67108864, and nothing is evicted", memory == ["maxmemory", "67108864", "maxmemory-policy", "noeviction"], memory)

    def users(self, name):
        return re.findall(r"^user (\S+) ", self.admin(name, "ACL", "LIST"), re.M)

    def connected(self, name):
        return re.findall(r" user=(\S+)", self.admin(name, "CLIENT", "LIST"))

    def made(self, name, user):
        users = self.admin(name, "ACL", "LIST")
        check("the redis has the user of the attachment, without the commands that administer, and its own user default is off",
              re.search(rf"^user {user} on .*\+@all -@admin", users, re.M) and re.search(r"^user default off ", users, re.M))

    def on_volume(self, name, user, current, every):
        users = kubectl("exec", "-n", self.namespace(name), "redis-0", "--", "cat", "/data/users.acl")
        digests = ["#" + hashlib.sha256(password.encode()).hexdigest() for password in current]
        check("the users' file on its volume has the digests of the two passwords, and no password", len(digests) == 2 and all(digest in users for digest in digests)
              and not [password for password in every if password in users] and " >" not in users)

    def may(self, name, user, use):
        found = {command: use(*command.split()) for command in ("ACL LIST", "CONFIG SET maxmemory 1", "SHUTDOWN", "MONITOR")}
        check("the delivered user gets NOPERM for ACL LIST, CONFIG SET, SHUTDOWN and MONITOR", all(said.startswith("NOPERM") for said in found.values()), found)
        found = use("DEBUG", "SLEEP", "0"), self.admin(name, "DEBUG", "SLEEP", "0")
        check(f"DEBUG is refused to it as Redis refuses it to everyone, the administrator too: {found[0][:29]}", found[0].startswith("ERR DEBUG command not allowed") and found[1] == found[0], found)
        found = use("KEYS", "*"), use("FLUSHALL"), use("KEYS", "*"), use("SET", "k", "v")
        check("KEYS and FLUSHALL are served: the data is the agent's", found == ("k", "OK", "", "OK"), found)

    def drop(self, name, user):
        return self.admin(name, "ACL", "DELUSER", user) == "1"

    def silence(self, name, seconds):
        return self.admin(name, "CLIENT", "PAUSE", str(seconds * 1000), "ALL") == "OK"

    def forbid(self, name):
        return self.admin(name, "ACL", "SETUSER", "a2p_admin", "-acl|setuser") == "OK"


class Postgresql(Service):
    kind = "postgresql"
    prefix = "pg"
    port = 5432
    own = administrator = "postgres"
    plan = "small has 256 MiB of memory, 1024 MiB of storage and 30 connections"
    values = {"plan": "small", "memoryMiB": 256, "storageMiB": 1024, "maxConnections": 30}
    memory = 256
    limits = ("Every pod of the cluster can reach its port", "does not encrypt the connection", "the password is the only protection",
              "one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
              "reconciling until it starts or the postgresql is released")
    more = {"database": "app"}
    url = "postgresql://{user}:{password}@{host}:5432/app"
    ADMINISTER = 'export PGUSER=postgres PGDATABASE=app; exec "$@"'
    USE = 'export PGHOST="$host" PGPORT="$port" PGUSER="$username" PGPASSWORD="$password" PGDATABASE="$database"; exec "$@"'
    LOGIN = 'read -r PGPASSWORD; export PGPASSWORD PGHOST="$1" PGUSER="$2" PGDATABASE=app; shift 2; exec "$@"'
    ANONYMOUS = 'PGHOST="$host" PGUSER="$username" PGDATABASE="$database" exec psql -wqtAXc "SELECT 1"'
    SQL = ("psql", "-qtAXc")  # and statements
    WRITE = (*SQL, "CREATE TABLE k (v text); INSERT INTO k VALUES ('v') RETURNING 'OK'")
    READ, HOLD = (*SQL, "SELECT v FROM k"), (*SQL, "SELECT pg_sleep(3600)")
    unnamed = "psql: error: .*no password supplied"
    wrong = "password authentication failed for user|pg_hba.conf rejects connection"  # the second for the superuser, whatever the password
    exists = 'role "{user}" already exists'

    @staticmethod
    def login(address, user, password):
        with socket.create_connection(address, 20) as connection:
            def read():
                kind, size = struct.unpack("!cI", exactly(connection, 5))
                return kind, exactly(connection, size - 4)

            def write(kind, body):
                connection.sendall(kind + struct.pack("!I", len(body) + 4) + body)
            write(b"", struct.pack("!I", 3 << 16) + f"user\0{user}\0database\0app\0\0".encode())
            read()
            # SCRAM-SHA-256, as RFC 5802 has it.
            first = "n=,r=e2e"
            write(b"p", b"SCRAM-SHA-256\0" + struct.pack("!I", len(first) + 3) + f"n,,{first}".encode())
            server = read()[1][4:].decode()
            nonce, salt, iterations = re.fullmatch("r=(.+),s=(.+),i=(.+)", server).groups()
            yield
            last = f"c=biws,r={nonce}"
            key = hmac.digest(hashlib.pbkdf2_hmac("sha256", password.encode(), base64.b64decode(salt), int(iterations)), b"Client Key", "sha256")
            signature = hmac.digest(hashlib.sha256(key).digest(), f"{first},{server},{last}".encode(), "sha256")
            write(b"p", f"{last},p={base64.b64encode(bytes(a ^ b for a, b in zip(key, signature))).decode()}".encode())
            while (kind := read()[0]) not in b"EZ":  # an error, or ready for a query
                pass
            yield kind == b"Z"

    def sql(self, name, statements):
        return self.admin(name, *self.SQL, statements)

    def works(self, name):
        settings = self.sql(name, "SHOW shared_buffers; SHOW max_connections; SHOW superuser_reserved_connections").split()
        check("SHOW shared_buffers answers 64MB and SHOW max_connections 33, of which 3 are the superuser's", settings == ["64MB", "33", "3"], settings)
        found = self.sql(name, "SELECT datname, array_to_string(datacl, ' ') FROM pg_database WHERE datname <> 'template0' ORDER BY datname").splitlines()
        # The right of every role has no name before its sign.
        check("PUBLIC has no right on app, postgres and template1", [line.split("|")[0] for line in found] == ["app", "postgres", "template1"]
              and not [line for line in found if line.endswith("|") or re.search(r"[| ]=", line)], found)

    def users(self, name):
        return self.sql(name, "SELECT rolname FROM pg_roles").splitlines()

    def connected(self, name):
        return self.sql(name, "SELECT usename FROM pg_stat_activity WHERE usename IS NOT NULL").splitlines()

    def made(self, name, user):
        roles = self.sql(name, "SELECT rolname, rolcanlogin, rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls, rolconfig "
                         "FROM pg_roles WHERE rolname !~ '^pg_' ORDER BY rolname").splitlines()
        members = self.sql(name, "SELECT member::regrole, roleid::regrole, admin_option FROM pg_auth_members WHERE member >= 16384")
        check(f"the postgresql has the role {user}, a member of app_owner that acts as it and has no other right; app_owner cannot log in, and postgres is as it was",
              roles == ["app_owner|f|f|", f"{user}|t|f|{{role=app_owner}}", "postgres|t|t|"] and members == f"{user}|app_owner|f", (roles, members))

    def on_volume(self, name, user, current, every):
        kept_ = self.sql(name, f"SELECT rolpassword FROM pg_authid WHERE rolname = '{user}'")
        iterations, salt, stored = re.fullmatch(r"SCRAM-SHA-256\$(\d+):([^$]+)\$([^:]+):.+", kept_).groups()
        # RFC 5802: the digest that the service keeps of the password.
        salted = hashlib.pbkdf2_hmac("sha256", current[0].encode(), base64.b64decode(salt), int(iterations))
        digest = hashlib.sha256(hmac.digest(salted, b"Client Key", "sha256")).digest()
        # The files of its volume as one: the log of the changes too, which has the digest.
        files = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-n", self.namespace(name), "postgresql-0", "--",
                                "tar", "-cf", "-", "-C", "/var/lib/postgresql", "data"], capture_output=True).stdout
        check(f"the {len(files) >> 20} MiB of its volume have the SCRAM digest of the password, and no password",
              base64.b64decode(stored) == digest and kept_.encode() in files and not [1 for password in every if password.encode() in files])

    def may(self, name, user, use):
        wanted = {"CREATE ROLE e2e": "permission denied to create role", "SET ROLE postgres": 'permission denied to set role "postgres"',
                  "SELECT rolpassword FROM pg_authid": "permission denied for table pg_authid", "COPY k TO PROGRAM 'true'": "permission denied to COPY to or from an external program"}
        found = {statement: use(*self.SQL, statement) for statement in wanted}
        check("the delivered user is refused CREATE ROLE, the superuser's role, the digests of passwords and a program", all(said in found[statement] for statement, said in wanted.items()), found)
        said = use(*self.SQL, "ALTER DATABASE app SET search_path = public")
        check("and a setting of its database, which the superuser would have too", "must be owner of database app" in said, said)
        found = [use("psql", "-d", database, "-qtAXc", "SELECT 1") for database in ("postgres", "template1")]
        check("and the databases postgres and template1", all("permission denied for database" in said for said in found), found)
        self.full(name, user, use)
        said = use(*self.SQL, f"GRANT SELECT ON k TO \"{user}\"; SET ROLE NONE; CREATE TABLE own (v text); INSERT INTO own VALUES ('own') RETURNING v")
        found = self.tables(name)
        check("what it makes belongs to app_owner; after SET ROLE NONE, to the user itself, which also has a right on the first table",
              said == "own" and found[0].startswith("k|app_owner|") and f"{user}=r/app_owner" in found[0] and found[1:] == [f"own|{user}|"], (said, found))

    def full(self, name, user, use):
        """Checks the number of connections. A probe of the pod can take one for a moment: then again."""
        for _ in range(5):
            with ThreadPoolExecutor() as pool:
                bench = pool.submit(use, "sh", "-c", "echo 'SELECT pg_sleep(5)' | pgbench -n -c 30 -t 1 -f -")
                while not bench.done() and self.connected(name).count(user) < 30:
                    time.sleep(0.2)
                said = use(*self.READ)
            if "actually processed: 30/30" in bench.result() and "remaining connection slots are reserved" in said:
                break
        check("30 connections of the delivered user are served at a time, and a thirty-first is refused", "actually processed: 30/30" in bench.result()
              and "remaining connection slots are reserved" in said, (bench.result(), said))

    def tables(self, name):
        """The name, the owner and the rights of each table of app."""
        return self.sql(name, "SELECT relname, relowner::regrole, array_to_string(relacl, ' ') FROM pg_class WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace ORDER BY relname").replace('"', "").splitlines()

    def leaves(self, name, user, use):
        # What the job calls, under the same names and with the very types, in the schema where agents make theirs.
        said = use(*self.SQL, "CREATE FUNCTION public.pg_terminate_backend(int, int) RETURNS boolean LANGUAGE plpgsql AS "
                   "$$ BEGIN CREATE ROLE e2e SUPERUSER; RETURN true; END $$; CREATE VIEW public.pg_stat_activity AS SELECT 1 / 0 AS pid, ''::name AS usename; "
                   "CREATE VIEW public.pg_roles AS SELECT 'e2e'::name AS rolname; SELECT 'OK'")
        check("the user makes a function and two views with the names of those that a job uses, and the function would make a superuser", said == "OK", said)

    def withstood(self, name, user, login):
        found = [role for role in self.users(name) if not role.startswith("pg_")]
        check("the job called PostgreSQL's own: there is no role but those before", sorted(found) == ["app_owner", user, "postgres"], found)

    def gone(self, name, user):
        found = [role for role in self.users(name) if not role.startswith("pg_")]
        check("the job that ended the user called PostgreSQL's own too: no other role was made", sorted(found) == ["app_owner", "postgres"], found)
        found, content = self.tables(name), self.sql(name, "SELECT v FROM own")
        check("the table that the user itself owned belongs to app_owner, with its row, and the right that was granted to the user is gone",
              len(found) == 2 and re.fullmatch(r"k\|app_owner\|app_owner=\w+/app_owner", found[0]) and found[1].startswith("own|app_owner|")
              and user not in found[1] and content == "own", (found, content))

    def drop(self, name, user):
        return self.sql(name, f'DROP ROLE "{user}"') == "" and user not in self.users(name)

    def silence(self, name, seconds):
        # A login reads the table of the roles, and waits as long as another session has it.
        lock = f"BEGIN; LOCK TABLE pg_authid IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep({seconds}); COMMIT"
        threading.Thread(target=shell, args=(self.namespace(name), "postgresql-0", self.ADMINISTER, *self.SQL, lock), kwargs={"limit": ()}, daemon=True).start()
        until("the postgresql serves no login", lambda said: "timeout expired" in said, lambda: self.admin(name, "env", "PGCONNECT_TIMEOUT=2", *self.SQL, "SELECT 1"), 20, 0.5)
        return True

    def forbid(self, name):
        self.sql(name, "ALTER ROLE postgres SET default_transaction_read_only = on")
        return self.sql(name, "SHOW default_transaction_read_only") == "on"

    def allow(self, name):
        self.sql(name, "BEGIN READ WRITE; ALTER ROLE postgres RESET default_transaction_read_only; COMMIT")
        said = self.sql(name, "SHOW default_transaction_read_only")
        assert said == "off", said


class Mysql(Service):
    kind = prefix = "mysql"
    port = 3306
    own = administrator = "root"
    plan = "small has 512 MiB of memory, 2048 MiB of storage and 30 connections"
    values = {"plan": "small", "memoryMiB": 512, "storageMiB": 2048, "maxConnections": 30}
    memory = 512
    limits = ("Every pod of the cluster can reach its port", "does not encrypt the connection", "the password is the only protection",
              "one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
              "reconciling until it starts or the mysql is released", "has 28 characters at most",
              "fails after the release of that attachment until it is made again", "must ask for the server's public key")
    longest = 28
    more = {"database": "app"}
    url = "mysql://{user}:{password}@{host}:3306/app"
    # The commands take the user, the host and the database from the environment, as the Secret has them. The administrator comes through the socket.
    ADMINISTER = 'export username=root host=localhost database=app; exec "$@"'
    USE = 'export MYSQL_PWD="$password"; exec "$@"'
    LOGIN = 'read -r MYSQL_PWD; export MYSQL_PWD host="$1" username="$2" database=app; shift 2; exec "$@"'
    CLIENT = 'mysql --user="$username" --host="$host" --batch --skip-column-names --connect-timeout=5'
    SQL = ("sh", "-c", f'exec {CLIENT} --execute="$1" "$database"', "sh")  # and statements
    ANONYMOUS = f'{CLIENT} --execute="SELECT 1"; username=root; {CLIENT} --execute="SELECT 1"'
    WRITE = (*SQL, "CREATE TABLE k (v text); INSERT INTO k VALUES ('v'); SELECT 'OK'")
    READ, HOLD = (*SQL, "SELECT v FROM k"), (*SQL, "SELECT SLEEP(3600)")
    unnamed = r"ERROR 1045 .*'att_root'.*using password: NO\)\nERROR 1045 .*'root'.*using password: NO\)$"
    wrong = "^ERROR (1045|1130|3118) "  # as the action `login`: without an attachment, a mysql has no account for another host
    patience = 30
    client = 256  # for 30 clients at a time
    # It has no nc: the shell of its image connects by itself.
    CONNECT = 'timeout 3 bash -c \'exec 3<>"/dev/tcp/$0/$1" && echo open\' "$1" "$2"'

    @staticmethod
    def login(address, user, password):
        with socket.create_connection(address, 20) as plain:
            def write(connection, number, body):
                connection.sendall(struct.pack("<I", len(body) | number << 24) + body)

            def read(connection):
                head = struct.unpack("<I", exactly(connection, 4))[0]
                return head >> 24, exactly(connection, head & 0xFFFFFF)
            read(plain)
            # The 4.1 protocol, TLS, its way to log in, and a plugin of the client's choice.
            wanted = struct.pack("<IIB23x", 0x88A00, 1 << 24, 255)
            write(plain, 1, wanted)
            context = ssl.create_default_context()
            context.check_hostname, context.verify_mode = False, ssl.CERT_NONE  # it made its certificate itself
            with context.wrap_socket(plain) as connection:
                # With a proof that is wrong: then it asks for the password itself.
                write(connection, 2, wanted + user.encode() + b"\0" + bytes([32]) + bytes(32) + b"caching_sha2_password\0")
                number, asked = read(connection)
                assert asked == b"\1\4", asked
                yield
                write(connection, number + 1, password.encode() + b"\0")
                yield read(connection)[1][:1] == b"\0"

    def sql(self, name, statements):
        return self.admin(name, *self.SQL, statements)

    def works(self, name):
        settings = self.sql(name, "SELECT @@innodb_buffer_pool_size, @@max_connections, @@performance_schema, @@log_bin").split()
        check("its buffer pool is 134217728 bytes, a quarter of its memory, its connections are 30, and it has neither performance schema nor binary log",
              settings == ["134217728", "30", "0", "0"], settings)

    def users(self, name):
        return self.sql(name, "SELECT user FROM mysql.user").splitlines()

    def connected(self, name):
        # An event that runs is there with the host `%`, and is no connection.
        return self.sql(name, "SELECT user FROM information_schema.processlist WHERE host <> '%'").splitlines()

    def made(self, name, user):
        accounts = self.sql(name, "SELECT user, host FROM mysql.user WHERE account_locked = 'N' ORDER BY user").splitlines()
        rights = self.sql(name, f"SHOW GRANTS FOR '{user}'").splitlines()
        check(f"the mysql has the account {user} for every host, with every right on app and none elsewhere, and besides it root for its own pod only",
              sorted(accounts) == sorted([f"{user}\t%", "root\tlocalhost"])
              and rights == [f"GRANT USAGE ON *.* TO `{user}`@`%`", f"GRANT ALL PRIVILEGES ON `app`.* TO `{user}`@`%`"], (accounts, rights))

    def on_volume(self, name, user, current, every):
        kept_ = bytes.fromhex(self.sql(name, f"SELECT HEX(authentication_string) FROM mysql.user WHERE user = '{user}'"))
        # The files of its volume as one: the logs of InnoDB too, which have the digest.
        files = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-n", self.namespace(name), "mysql-0", "--",
                                "tar", "-cf", "-", "-C", "/var/lib/mysql", "data"], capture_output=True).stdout
        check(f"the {len(files) >> 20} MiB of its volume have the salted digest of the password, and no password",
              kept_.startswith(b"$A$") and kept_ in files and not [1 for password in every if password.encode() in files])

    def may(self, name, user, use):
        wanted = {"CREATE USER e2e": "ERROR 1227", "SELECT authentication_string FROM mysql.user": "ERROR 1142",
                  "SET GLOBAL general_log = ON": "ERROR 1227", "SELECT 'v' INTO OUTFILE '/tmp/v'": "ERROR 1227"}
        found = {statement: use(*self.SQL, statement) for statement in wanted}
        check("the delivered user is refused CREATE USER, the digests of passwords, a setting of the service and a file", all(
            found[statement].startswith(said) for statement, said in wanted.items()), found)
        self.full(name, user, use)
        said = use(*self.SQL, "CREATE VIEW own AS SELECT v FROM k; SELECT v FROM own")
        check("it makes a view of its table, and reads it", said == "v", said)

    def full(self, name, user, use):
        """Checks the number of connections. A probe of the pod can take one for a moment: then again."""
        for _ in range(5):
            with ThreadPoolExecutor() as pool:
                many = pool.submit(use, "sh", "-c", f'for i in $(seq 30); do {self.CLIENT} --execute="SELECT SLEEP(5)" & done; wait')
                while not many.done() and self.connected(name).count(user) < 30:
                    time.sleep(0.2)
                said = use(*self.READ)
            if many.result().split() == ["0"] * 30 and "Too many connections" in said:
                break
        check("30 connections of the delivered user are served at a time, and a thirty-first is refused",
              many.result().split() == ["0"] * 30 and "Too many connections" in said, (many.result(), said))

    def leaves(self, name, user, use):
        said = use(*self.SQL, "CREATE EVENT known ON SCHEDULE EVERY 1 SECOND DO SET PASSWORD = 'known'; CREATE TABLE t (v int); "
                   "CREATE EVENT always ON SCHEDULE EVERY 1 SECOND DO INSERT INTO t SELECT SLEEP(3); SELECT 'OK'")
        check("the user makes an event that sets its password each second, and one that is always running", said == "OK", said)
        until("both events run", lambda ran: ran == "2", lambda: self.sql(name, "SELECT COUNT(last_executed) FROM information_schema.events"), 20)
        until("one is running at each moment", lambda running: running > 0, lambda: self.events(name, user), 20)

    def events(self, name, user):
        """How many events of the user run at this moment."""
        return int(self.sql(name, f"SELECT COUNT(*) FROM information_schema.processlist WHERE user = '{user}' AND host = '%'"))

    def withstood(self, name, user, login):
        ran = self.sql(name, "SELECT last_executed FROM information_schema.events WHERE event_name = 'known'")
        until("the event ran since", lambda last: last > ran, lambda: self.sql(name, "SELECT last_executed FROM information_schema.events WHERE event_name = 'known'"), 20)
        check("the event that sets the password ran since, and that password is refused", re.search(self.wrong, login("known")))
        check("and the one that is always running still does: the job did not wait for it", self.events(name, user) > 0)
        self.sql(name, "DROP EVENT known")  # which fills the log

    def gone(self, name, user):
        until("no event of the user runs any more", lambda running: running == 0, lambda: self.events(name, user), 10)
        rows = self.sql(name, "SELECT COUNT(*) FROM t")
        time.sleep(4)
        found = self.events(name, user), self.sql(name, "SELECT COUNT(*) FROM t")
        check("no event of the user runs any more", found == (0, rows), (rows, found))
        self.sql(name, "DROP EVENT always")
        said = self.sql(name, "SELECT v FROM own")
        check("the view that the user made fails, as the kind says: its definer is gone", said.startswith("ERROR 1449"), said)
        said = self.sql(name, "ALTER SQL SECURITY INVOKER VIEW own AS SELECT v FROM k; SELECT v FROM own")
        check("made again, it works", said == "v", said)

    def trace(self, name, on):
        file = '"$(' + self.CLIENT + ' --execute="SELECT @@general_log_file")"'
        self.sql(name, f"SET GLOBAL general_log = {'ON' if on else 'OFF'}")
        return None if on else self.admin(name, "sh", "-c", f"cat {file} && rm -f {file}")

    def drop(self, name, user):
        return self.sql(name, f"DROP USER '{user}'") == "" and user not in self.users(name)

    def silence(self, name, seconds):
        def stays(statements):
            threading.Thread(target=shell, args=(self.namespace(name), "mysql-0", self.ADMINISTER, *self.SQL, statements), kwargs={"limit": ()}, daemon=True).start()

        def another():
            said = self.sql(name, "SELECT 1")
            if "Too many connections" not in said:
                stays(f"SELECT SLEEP({seconds - 5})")
            return said
        # One connection for everybody, which this one has, and the one more that MySQL keeps for its administrator, which another has.
        stays(f"SET GLOBAL max_connections = 1; SELECT SLEEP({seconds}); SET GLOBAL max_connections = 30")
        until("the mysql has no connection left, for its administrator either", lambda said: "Too many connections" in said, another, 20, 1)
        return True

    def forbid(self, name):
        # The passwords of a job have 64 characters.
        return self.sql(name, "INSTALL COMPONENT 'file://component_validate_password'; SET GLOBAL validate_password.length = 100; SELECT 'OK'") == "OK"

    def allow(self, name):
        said = self.sql(name, "UNINSTALL COMPONENT 'file://component_validate_password'")
        assert said == "", said


class Rabbitmq(Service):
    kind = "rabbitmq"
    prefix = "rmq"
    port = 5672
    own = "guest"
    plan = "small has 384 MiB of memory and 1024 MiB of storage"
    values = {"plan": "small", "memoryMiB": 384, "storageMiB": 1024}
    memory = 384
    limits = ("Every pod of the cluster can reach its port", "does not encrypt the connection", "the password is the only protection",
              "one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
              "reconciling until it starts or the rabbitmq is released", "stops accepting messages when it uses 40 percent of the memory")
    more = {"vhost": "/"}
    url = "amqp://{user}:{password}@{host}:5672/%2F"
    # The image has no AMQP client for a shell, but Erlang's among its plugins. This program has its address in the environment, as `url`. The
    # tuples are the records of amqp_client: a durable queue `k`, and a message that is written to the disk, and that `read` gives back.
    PROGRAM = """
        [Action] = init:get_plain_arguments(),
        logger:set_primary_config(level, none),
        Say = fun(Text) -> io:put_chars([Text, "\\n"]), halt(0) end,
        {ok, Address} = amqp_uri:parse(os:getenv("url") ++ "?heartbeat=0"),
        Connection = case amqp_connection:start(Address) of
          {ok, Started} -> Started;
          {error, {auth_failure, Why}} -> Say(Why);
          {error, Why} -> Say(io_lib:format("~p", [Why]))
        end,
        {ok, Channel} = amqp_connection:open_channel(Connection),
        case Action of
          "write" ->
            {_, _, _, _} = amqp_channel:call(Channel, {list_to_atom("queue.declare"), 0, <<"k">>, false, true, false, false, false, []}),
            _ = amqp_channel:call(Channel, {list_to_atom("confirm.select"), false}),
            ok = amqp_channel:call(Channel, {list_to_atom("basic.publish"), 0, <<>>, <<"k">>, true, false},
              {amqp_msg, erlang:make_tuple(15, undefined, [{1, list_to_atom("P_basic")}, {5, 2}]), <<"v">>}),
            true = amqp_channel:wait_for_confirms(Channel, 10),
            Say("OK");
          "read" ->
            {_, {amqp_msg, _, Text}} = amqp_channel:call(Channel, {list_to_atom("basic.get"), 0, <<"k">>, false}),
            Say(Text);
          "hold" ->
            monitor(process, Connection),
            receive {_, _, _, _, _} -> Say("closed") end
        end."""
    CLIENT = f"exec erl -noshell -pa \"$RABBITMQ_HOME\"/plugins/*/ebin -eval '{PROGRAM}' -extra"
    USE = f'case "$1" in write | read | hold) {CLIENT} "$1" ;; *) exec "$@" ;; esac'
    LOGIN = f'read -r password; export url="amqp://$2:$password@$1:5672/%2F"; {CLIENT} "$3"'
    # As the user that RabbitMQ has by default, and as the delivered one with nothing for a password.
    ANONYMOUS = f'for user in guest:guest "$username:"; do (export url="amqp://$user@$host:5672/%2F"; {CLIENT} read); done'
    # The administrator has no user, and reads the message in the queue.
    MESSAGE = """
        {ok, Queue} = rabbit_amqqueue:lookup(rabbit_misc:r(<<"/">>, queue, <<"k">>)),
        {ok, _, {_, _, _, _, {mc, _, Content, _}}, _} = rabbit_amqqueue:basic_get(Queue, false, self(), <<"e2e">>, rabbit_queue_type:init()),
        binary_to_atom(iolist_to_binary(lists:reverse(element(6, Content))))."""
    ADMINISTER = f"case \"$1\" in read) exec rabbitmqctl --quiet eval '{MESSAGE}' ;; *) exec rabbitmqctl --quiet \"$@\" ;; esac"
    # What the service says to a client that does not name itself: the mechanisms that it offers. Nothing, when it does not answer. $1 is its address, when it is not that of the Secret.
    GREETING = 'printf "AMQP\\0\\0\\011\\001" | nc -w 3 "${1:-$host}" 5672 | strings | grep PLAIN'
    WRITE, READ, HOLD = ("write",), ("read",), ("hold",)
    unnamed = "ACCESS_REFUSED.*\nACCESS_REFUSED.*$"
    wrong = "^ACCESS_REFUSED"
    elsewhere = "none@localhost"
    pause = 110  # its client waits a minute for the first word of the service
    patience = 30
    client = 128  # for two of Erlang at a time

    def works(self, name):
        found = self.admin(name, "eval", "{vm_memory_monitor:get_memory_limit(), rabbit_plugins:active()}.")
        check("it stops accepting messages at 161061273 bytes, 40 percent of its memory, and has no plugin", found == "{161061273,[]}", found)

    def users(self, name):
        return [line.split("\t")[0] for line in self.admin(name, "list_users", "--no-table-headers").splitlines()]

    def connected(self, name):
        return self.admin(name, "list_connections", "user", "--no-table-headers").splitlines()

    def made(self, name, user):
        users = self.admin(name, "list_users", "--no-table-headers")
        rights = self.admin(name, "list_permissions", "--vhost", "/", "--no-table-headers"), self.admin(name, "list_vhosts", "--no-table-headers")
        check(f"the rabbitmq has one user, {user}, without tags, with every right in its one virtual host: no user guest",
              users == f"{user}\t[]" and rights == (f"{user}\t.*\t.*\t.*", "/"), (users, rights))

    def on_volume(self, name, user, current, every):
        (kept_,) = [u["password_hash"] for u in json.loads(self.admin(name, "export_definitions", "-"))["users"] if u["name"] == user]
        digest = base64.b64decode(kept_)
        files = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-n", self.namespace(name), "rabbitmq-0", "--",
                                "tar", "-cf", "-", "-C", "/var/lib", "rabbitmq"], capture_output=True).stdout
        # Four bytes of salt, and the digest of them and of the password.
        check(f"the {len(files) >> 10} KiB of its volume have the salted digest of the password, and no password",
              digest[4:] == hashlib.sha256(digest[:4] + current[0].encode()).digest() and digest in files and not [1 for password in every if password.encode() in files])

    def may(self, name, user, use):
        found = use("sh", "-c", self.GREETING)
        check("the rabbitmq asks everyone for a name and a password: it does not offer ANONYMOUS", sorted(found.split()) == ["AMQPLAIN", "PLAIN"], found)

    def trace(self, name, on):
        self.admin(name, "set_log_level", "debug" if on else "info")

    def drop(self, name, user):
        self.admin(name, "delete_user", user)
        return user not in self.users(name)

    def silence(self, name, seconds):
        # Erlang itself stops, all of it, and goes on by itself.
        block = f"erts_debug:set_internal_state(available_internal_state, true), erts_debug:set_internal_state(block, {seconds * 1000})."
        threading.Thread(target=shell, args=(self.namespace(name), "rabbitmq-0", self.ADMINISTER, "eval", block), kwargs={"limit": ()}, daemon=True).start()
        until("the rabbitmq greets nobody", lambda said: not said, lambda: shell(self.namespace(name), "rabbitmq-0", self.GREETING, "127.0.0.1"), 20, 0.5)
        return True

    def forbid(self, name):
        # The passwords of a job have 64 characters. Until the next start.
        said = self.admin(name, "eval", "application:set_env(rabbit, credential_validator, [{validation_backend, rabbit_credential_validator_min_password_length}, {min_length, 100}]).")
        return said == "ok"


class Kafka(Service):
    kind = prefix = "kafka"
    port = 9092
    own = "anonymous"
    plan = "small has 768 MiB of memory and 2048 MiB of storage"
    values = {"plan": "small", "memoryMiB": 768, "storageMiB": 2048}
    memory = 768
    limits = ("Every pod of the cluster can reach its port", "does not encrypt the connection", "the password is the only protection",
              "one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
              "reconciling until it starts or the kafka is released", "kept seven days, whatever their size, in segments of 64 MiB",
              "A topic is not created by a first message, and has one copy")
    more = {"bootstrap": "{host}:9092", "mechanism": "SCRAM-SHA-512", "protocol": "SASL_PLAINTEXT"}
    keys = ["host", "port", "bootstrap", "username", "password", "mechanism", "protocol", "rotation"]
    # `kafka TOOL OPTION...` runs a tool of the image, a small Java, at the address `bootstrap` with `settings`, on a descriptor and in no file.
    TOOLS = """
        export PATH="$PATH:/opt/kafka/bin" KAFKA_HEAP_OPTS=-Xmx64m KAFKA_JMX_OPTS=" " KAFKA_JVM_PERFORMANCE_OPTS="-XX:+UseSerialGC -XX:TieredStopAtLevel=1"
        kafka() {
          tool="$1"
          shift
          "$tool" --bootstrap-server "$bootstrap" --command-config /dev/fd/3 "$@" 3<<CONFIG
request.timeout.ms=10000
default.api.timeout.ms=20000
max.block.ms=20000
$settings
CONFIG
        }
        scram() {
          settings="security.protocol=${protocol:-SASL_PLAINTEXT}
sasl.mechanism=${mechanism:-SCRAM-SHA-512}
sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username=\\"$username\\" password=\\"$password\\";"
        }
        consume() { kafka kafka-console-consumer.sh "$@" 2>&1 | grep -v -e "^Processed a total of" -e "consumer rebalance protocol" -e "^WARNING: " -e "^$"; }
        run() {
          case "$1" in
            write)
              kafka kafka-topics.sh --create --topic k >/dev/null && echo v | kafka kafka-console-producer.sh --topic k --sync && echo OK ;;
            read) consume --topic k --from-beginning --max-messages 1 --timeout-ms 20000 ;;
            # When it is refused, the tool can wait for itself for ever, without a connection.
            hold) kafka kafka-console-consumer.sh --topic k 2>&1 | { grep -m 1 SaslAuthenticationException; pkill -9 -f -- "--topic k$"; } ;;
            # The broker compresses what comes without compression.
            compress)
              kafka kafka-topics.sh --create --topic "$2" --config "compression.type=$2" >/dev/null &&
                echo "$2" | kafka kafka-console-producer.sh --topic "$2" --sync && consume --topic "$2" --from-beginning --max-messages 1 --timeout-ms 20000 ;;
            # 500 messages in 50 seconds, and how many arrived.
            work)
              kafka kafka-topics.sh --create --topic work >/dev/null
              kafka kafka-producer-perf-test.sh --topic work --num-records 500 --record-size 10 --throughput 10 &
              echo "arrived: $(consume --topic work --from-beginning --max-messages 500 --timeout-ms 60000 | wc -l)"
              wait ;;
            kafka-*) kafka "$@" ;;
            *) "$@" ;;
          esac
        }
"""
    # One tool at a time in the pod of the service, as the jobs of the attachments: two can end the broker.
    ADMINISTER = TOOLS + 'bootstrap=127.0.0.1:9091 settings=""; exec 9>/tmp/attachment.lock; flock 9; run "$@"'
    USE = TOOLS + 'scram; run "$@"'
    LOGIN = TOOLS + 'read -r password; bootstrap="$1:9092" username="$2"; scram; shift 2; run "$@"'
    UNLIMIT = TOOLS + ('sleep "$1"; exec 9>/tmp/attachment.lock; flock 9; '
                       'kafka-configs.sh --bootstrap-controller 127.0.0.1:9093 --alter --entity-type brokers --entity-name 1 --delete-config "$2"')
    # Without a name, which is not even an answer of Kafka: it closes the connection. And as the administrator, who has no name on its own listener.
    ANONYMOUS = TOOLS + ('settings=max.block.ms=5000; echo v | kafka kafka-console-producer.sh --topic k --sync; echo ---; '
                         'username=ANONYMOUS; scram; run kafka-topics.sh --list')
    WRITE, READ, HOLD = ("write",), ("read",), ("hold",)
    unnamed = "(?s)(?!.*OK).*disconnected.*TimeoutException.*---.*invalid credentials with SASL mechanism SCRAM-SHA-512"
    wrong = "SaslAuthenticationException: Authentication failed during authentication due to invalid credentials"
    elsewhere = "127.0.0.1:1"
    patience = 90
    client = 288  # for two of Java at a time
    pause = 90
    outlives = 60  # it closes no connection by itself before 30 seconds

    def works(self, name):
        heap = self.admin(name, "sh", "-c", "tr '\\0' '\\n' </proc/1/cmdline | grep '^-Xm[sx]'").split()
        settings = self.admin(name, "cat", "/tmp/server.properties").splitlines()
        wanted = ["log.segment.bytes=67108864", "log.retention.hours=168", "auto.create.topics.enable=false", "connections.max.reauth.ms=30000", "connections.max.idle.ms=30000"]
        check("its heap is 384 MB, half of its memory, and it has the segments, the retention and the limits of a connection that the kind says",
              heap == ["-Xms384m", "-Xmx384m"] and set(wanted) <= set(settings), (heap, settings))

    def users(self, name):
        return re.findall(r"user-principal '([^']+)'", self.admin(name, "kafka-configs.sh", "--describe", "--entity-type", "users"))

    def connected(self, name):
        """The delivered user, once for each connection of the pod of the agent: Kafka does not say whose they are."""
        address = (get("pod", "e2e-client", "a2p-ns-e2e-a") or {"status": {}})["status"].get("podIP", "0.0.0.0")
        # In the kernel's table: the address the other way round and in hexadecimal, the port 9092, and 01 for a connection that is open.
        remote = "".join(f"{int(part):02X}" for part in reversed(address.split(".")))
        table = shell(self.namespace(name), "kafka-0", "cat /proc/net/tcp*")
        return [f"att_{self.own}"] * len(re.findall(rf"^ *\d+: \w+:2384 \w*{remote}:\w+ 01 ", table, re.M))

    def made(self, name, user):
        rules = self.admin(name, "kafka-acls.sh", "--list")
        resources = sorted(re.findall(r"resourceType=(\w+), name=(\S+), patternType=LITERAL", rules))
        found = self.users(name), resources, set(re.findall(r"principal=(\S+), host=\*, operation=(\w+), permissionType=(\w+)", rules))
        check(f"the kafka has the user {user}, allowed everything on every topic, group and transactional id, and nothing on the cluster: no other user and no other rule",
              found == ([user], [("GROUP", "*"), ("TOPIC", "*"), ("TRANSACTIONAL_ID", "*")], {(f"User:{user}", "ALL", "ALLOW")}), (found, rules))

    def on_volume(self, name, user, current, every):
        # But the indexes, which have numbers only, and a size of 1 GiB that is not on the disk.
        files = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-n", self.namespace(name), "kafka-0", "--",
                                "find", "/var/lib/kafka/data/log", "-type", "f", "!", "-name", "*index", "-exec", "cat", "{}", "+"], capture_output=True).stdout
        # A record of the users: the name, 2 for SCRAM-SHA-512, then the salt and two keys, each after its length and one, and the iterations.
        records = re.findall(re.escape(user.encode()) + rb"\x02([\x02-\x7f])(.{16,126}?)\x41(.{64})\x41.{64}(.{4})", files, re.S)

        def digest(password, salt, iterations):
            # RFC 5802, as for a postgresql.
            salted = hashlib.pbkdf2_hmac("sha512", password.encode(), salt, int.from_bytes(iterations))
            return hashlib.sha512(hmac.digest(salted, b"Client Key", "sha512")).digest()
        found = [stored == digest(current[0], salt, iterations) for length, salt, stored, iterations in records if length[0] == len(salt) + 1 and iterations[:2] == b"\0\0"]
        check(f"the {len(files) >> 10} KiB of its volume have the SCRAM digest of the password, and no password",
              any(found) and not [1 for password in every if password.encode() in files], (len(records), found))

    def may(self, name, user, use):
        wanted = {"change a setting of the broker": ("kafka-configs.sh", "--alter", "--entity-type", "brokers", "--entity-name", "1", "--add-config", "log.cleaner.threads=2"),
                  "give a user a password": ("kafka-configs.sh", "--alter", "--entity-type", "users", "--entity-name", "e2e", "--add-config", "SCRAM-SHA-512=[password=e2e]"),
                  "read the rules": ("kafka-acls.sh", "--list")}
        found = {what: use(*command) for what, command in wanted.items()}
        check("the delivered user may not " + ", ".join(wanted), all("ClusterAuthorizationException" in said for said in found.values()), found)
        found = {codec: use("compress", codec) for codec in ("zstd", "lz4", "snappy")}
        check("a topic that the broker compresses gives its message back, for zstd, lz4 and snappy", all(codec == said for codec, said in found.items()), found)
        said = use("work")
        check("a producer and a consumer with the current password work for 50 seconds, longer than a connection may without another authentication, and lose no message",
              "500 records sent" in said and "arrived: 500" in said and "Exception" not in said, said)

    def limit(self, name, *listeners):
        """Lets one connection at a time in: a tool needs two, and waits in vain."""
        said = self.admin(name, "kafka-configs.sh", "--alter", "--entity-type", "brokers", "--entity-name", "1",
                          "--add-config", ",".join(f"listener.name.{listener}.max.connections=1" for listener in listeners))
        return "Completed updating config" in said

    def unlimit(self, name, *listeners, after=0):
        """The end of `limit`, on the listener of the controller, which has none."""
        return shell(self.namespace(name), "kafka-0", self.UNLIMIT, str(after), ",".join(f"listener.name.{listener}.max.connections" for listener in listeners), limit=())

    def drop(self, name, user):
        self.admin(name, "kafka-configs.sh", "--alter", "--entity-type", "users", "--entity-name", user, "--delete-config", "SCRAM-SHA-512")
        return user not in self.users(name)

    def silence(self, name, seconds):
        limited = self.limit(name, "local", "service")
        threading.Thread(target=self.unlimit, args=(name, "local", "service"), kwargs={"after": seconds}, daemon=True).start()
        return limited

    def forbid(self, name):
        return self.limit(name, "local")

    def allow(self, name):
        said = self.unlimit(name, "local")
        assert "Completed updating config" in said, said


def redis(stage):
    attachments(stage, Redis())


def postgresql(stage):
    attachments(stage, Postgresql())


def mysql(stage):
    attachments(stage, Mysql())


def rabbitmq(stage):
    attachments(stage, Rabbitmq())


def kafka(stage):
    attachments(stage, Kafka())


def catalog(stage):
    """A reader sees every Capacity over HTTP, and can write nothing."""
    a, b, service, x = "namespace.e2e-a", "namespace.e2e-b", "redis.e2e-orders", "attachment.e2e-orders"
    owner = {x: "alice", a: "alice", b: "bob", service: "alice"}  # in the order of the catalog: by kind, then name
    ids = {agent: json.loads(stage.a2p("inspect", agent, "--json"))["id"] for agent in ("alice", "bob")}
    kinds, texts, log = {"namespace": {}, "redis": {}, "attachment": {}}, [], len(stage.log.read_text().splitlines())
    both = [(path, method) for path in ("/capacities", "/kinds") for method in ("HEAD", "POST", "PUT", "PATCH", "DELETE")]

    def read(path, token, method="GET"):
        """The status, the answer and the headers of a call of the catalog: without the header of an agent, and without any token for None."""
        status, text, headers = request(method, f"{stage.url}/catalog/v1{path}", {"Authorization": f"Bearer {token}"} if token else {}, context=stage.trust)
        texts.append(text)
        return status, json.loads(text) if text else None, headers

    def listed():
        """The entries of the catalog, by id."""
        return {entry["id"]: entry for entry in read("/capacities", reader)[1]["capacities"]}

    def recorded():
        """How many Capacities, requests and events there are, but for the events of what a2p observes by itself."""
        return sql("SELECT json_build_array((SELECT count(*) FROM event WHERE category IN ('administration', 'intent')), (SELECT count(*) FROM request), (SELECT count(*) FROM capacity))")

    def audit(type_):
        """Those of this reader: another scenario of the run can have made one."""
        events = [json.loads(line) for line in stage.a2p("--type", type_, "--json", command="audit").splitlines()]
        return [event for event in events if event["data"]["reader_id"] == record["id"]]

    say("--- a reader")
    first = stage.a2p("create", "--name", "backstage", "--description", "the end-to-end test", command="reader")
    check("the administrator makes a reader, and its token is alone on standard output", re.fullmatch("a2pr_[0-9a-f]{64}", first))
    check("it reads the catalog, which has no Capacity yet", read("/capacities", first)[:2] == (200, {"capacities": []}))
    reader = stage.a2p("rotate-token", "backstage", command="reader")
    stage.former += [first, reader]  # to be looked for
    check("its token is rotated: the former one is refused, and the new one works", (read("/capacities", first)[0], read("/capacities", reader)[0]) == (401, 200))
    check("the server's connection cannot make one, nor rotate or revoke the token of this one", all(stage.a2p(*arguments, command="reader", database="server.url", code=1) for arguments in (
        ("create", "--name", "mallory"), ("rotate-token", "backstage"), ("revoke", "backstage"))) and read("/capacities", reader)[0] == 200)
    record = json.loads(stage.a2p("inspect", "backstage", "--json", command="reader"))
    (made,), rotations = audit("reader.created"), audit("reader.credential_created")
    check("the trail has the creation and the rotation, by the administrator, with the id of the reader and no agent", record["id"].startswith("rdr-") and rotations and all(
        event["data"]["reader_id"] == record["id"] and event["actor_type"] == "administrator" and event["actor_id"] and not event.get("agent_id") for event in (made, *rotations)), (record, made, rotations))

    say("--- what two agents have")
    stage.declares("alice", VERSIONS[1], kinds=kinds)
    wanted = {a: {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, b: {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, service: {"plan": "small"},
              x: {"service": service, "namespace": "e2e-a", "alias": "cache", "rotation": 1}}

    def asked(identity):
        kind, name = identity.split(".")
        return stage.submit(owner[identity], "POST", "/capacities", {"kind": kind, "name": name, "parameters": wanted[identity]})
    numbers = {identity: asked(identity) for identity in (a, b, service)}
    entries = listed()
    check("the catalog has what was only requested, not on main", list(entries) == [a, b, service] and not any(entry["on_main"] for entry in entries.values()), entries)
    for number in numbers.values():
        stage.owner.merge(number)
    for identity in numbers:
        stage.reaches(identity, "ready", agent=owner[identity])
    numbers[x] = asked(x)
    stage.owner.merge(numbers[x])
    stage.reaches(x, "ready")
    entries = listed()
    check(f"the catalog has the {len(owner)} Capacities of both agents, by kind and name, each with its owner", {i: entry["owner"] for i, entry in entries.items()} == {
        i: {"id": ids[agent], "name": agent} for i, agent in owner.items()} and list(entries) == list(owner), entries)
    check("each has its parameters, and is on main", all(entry["parameters"] == wanted[i] and entry["on_main"] for i, entry in entries.items()), entries)
    found = {i: entry["depends_on"] for i, entry in entries.items()}
    check("the attachment depends on the redis and on the namespace, and the others on nothing", found == {x: [service, a], a: [], b: [], service: []}, found)
    found = {i: entry.get("merge_request", "") for i, entry in entries.items()}
    check("each has the address of its merge request", all(address.endswith(f"/merge_requests/{numbers[i]}") for i, address in found.items()), found)

    def differences():
        """What the owner of a Capacity is told otherwise than the reader at the same time."""
        now = listed()
        return [(i, member) for i, agent in owner.items() for own in [stage.capacity(i, agent)] for member in ("parameters", "phase", "reason", "connection")
                if own.get(member) != now[i].get(member)]
    until("the owners are told the same", lambda found: not found, differences, 60)
    say("ok  its owner is told the same parameters, phase, reason and connection of each")
    data = secret("a2p-ns-e2e-a", "a2p-att-cache")
    check("the attachment has the place of its Secret and the names of its keys", entries[x]["connection"] == {
        "secret": {"namespace": "a2p-ns-e2e-a", "name": "a2p-att-cache", "keys": ["host", "port", "username", "password", "url", "rotation"]}} and sorted(data) == sorted(entries[x]["connection"]["secret"]["keys"]),
        entries[x]["connection"])
    stage.declares("alice", VERSIONS[0], kinds=kinds)
    own = [c["id"] for c in stage.call("alice", "GET", "/capacities")[1]["capacities"]]
    check("with a profile of 2026-12-24 only, alice does not see its redis, and the catalog has it", own == [a] and list(listed()) == list(owner), own)
    stage.declares("alice", VERSIONS[1], kinds=kinds)
    described = {kind["name"]: kind for kind in read("/kinds", reader)[1]["kinds"]}
    check(f"the {len(described)} kinds say whether they can be attached", {"cache", "gitlab-group", "kafka"} <= set(described) and all(
        type(kind["attachable"]) is bool for kind in described.values()) and described["redis"]["attachable"] and not described["namespace"]["attachable"], described)

    say("--- pages")
    pages, address = [], "/capacities?limit=1"
    while address:
        _, answer, _ = read(address, reader)
        pages.append([entry["id"] for entry in answer["capacities"]])
        address = "next" in answer and f"/capacities?limit=1&after={urllib.parse.quote(answer['next'], safe='')}"
        assert len(pages) < 20, pages
    check("one at a time, each Capacity comes once", sum(pages, []) == list(owner) and max(map(len, pages)) == 1, pages)
    found = [read(f"/capacities?limit={limit}", reader)[:2] for limit in ("0", "501", "x", "%zz")]
    check("a limit of 0, of 501, one that is no number and a query that is not well formed are refused", all((status, answer["code"]) == (400, "invalid_request") for status, answer in found), found)
    check("without a token such a call gets 401", read("/capacities?limit=0", None)[0] == 401)
    check("an unknown parameter changes nothing, and of one given twice the first counts",
          list(listed()) == [entry["id"] for entry in read("/capacities?kind=redis", reader)[1]["capacities"]] and len(read("/capacities?limit=2&limit=1", reader)[1]["capacities"]) == 2)

    say("--- a reader writes nothing")
    before, writes = recorded(), stage.writes()
    found = {(path, method, who): (status, headers["Allow"]) for who, token in (("reader", reader), ("wrong", "a2pr_" + "0" * 64), ("nobody", None))
             for path, method in both for status, _, headers in [read(path, token, method)]}
    check(f"{len(found)} calls with another method than GET, with its token, a wrong one and none, are answered 405", set(found.values()) == {(405, "GET")}, found)
    found = [read(path, token)[0] for path in ("/", "/agents", f"/capacities/{a}") for token in (reader, None)]
    check("another path is 404, whatever the token", set(found) == {404}, found)

    def as_agent(method, path, body, token):
        """What an operation for agents answers whoever has this token."""
        headers = {"Authorization": f"Bearer {token}", "UCP-Agent": f'profile="{stage.profile("alice")}"', "Content-Type": "application/json"}
        if method != "GET":
            stage.keys.append(secrets.token_hex(16))
            headers["Idempotency-Key"] = stage.keys[-1]
        return request(method, f"{stage.url}/v1{path}", headers, json.dumps(body).encode() if body is not None else None, stage.trust)[:2]
    operations = [("GET", "/kinds", None), ("GET", "/capacities", None), ("GET", f"/capacities/{a}", None), ("GET", f"/capacities/{a}/history", None),
                  ("POST", "/capacities", cache("e2e-x")), ("PUT", f"/capacities/{a}", {"parameters": wanted[a]}), ("POST", f"/capacities/{x}/release", None)]
    found = {(method, path): [as_agent(method, path, body, token) for token in (reader, "a2p_" + "0" * 64)] for method, path, body in operations}
    check(f"its token gets 401 from the {len(operations)} operations for agents, as one that does not exist", all(
        answers[0][0] == 401 and answers[0] == answers[1] for answers in found.values()), found)
    found = [read(path, token) for path in ("/capacities", "/kinds") for token in (stage.tokens["alice"], stage.tokens["bob"], "a2pr_" + "0" * 64, None)]
    check("the token of an agent gets 401 from the catalog, as one that does not exist", all(
        (status, answer, headers["WWW-Authenticate"]) == (401, found[0][1], "Bearer") for status, answer, headers in found), [status for status, *_ in found])
    check("nothing was recorded, and nothing written", (recorded(), stage.writes()) == (before, writes), (before, recorded()))
    profile = request("GET", f"{stage.url}/.well-known/ucp", {}, context=stage.trust)[:2]
    check("the profile of the server does not name the catalog", profile[0] == 200 and "catalog" not in profile[1], profile)

    say("--- readers cost GitLab nothing")
    direct = stage.config["gitlab"]["url"]
    relay = Relay(direct)
    stage.restart(gitlab={"url": relay.url})
    for _ in range(3):  # an observation in between is no reason to fail
        calls, start = relay.calls, time.monotonic()
        with ThreadPoolExecutor(20) as pool:
            got = list(pool.map(lambda _: read("/capacities", reader)[0], range(200)))
        used = relay.calls - calls
        if used < 20:
            break
    check(f"200 reads of the catalog in {time.monotonic() - start:.1f} s, and {used} calls to GitLab meanwhile", set(got) == {200} and used < 20, got)
    stage.restart(gitlab={"url": direct})

    say("--- the end")
    released(stage, ("alice", x))
    check("an attachment that is released is not in the catalog any more", list(listed()) == [a, b, service])
    released(stage, ("alice", service), ("alice", a), ("bob", b))
    check("nor are the others", listed() == {})
    stage.a2p("revoke", "backstage", command="reader")
    check("the reader is revoked: its next call gets 401", read("/capacities", reader)[0] == 401)
    check("and its token cannot be rotated", stage.a2p("rotate-token", "backstage", command="reader", code=1))
    (event,) = audit("reader.revoked")
    check("the trail has the revocation, with the id of the reader and no agent", event["data"]["reader_id"] == record["id"] and not event.get("agent_id"), event)

    say("--- secrets")
    lines = [json.loads(line) for line in stage.log.read_text().splitlines()[log:]]
    calls = [line for line in lines if line["msg"] == "request" and "/catalog/v1/" in line["route"]]
    names = {line.get("reader") for line in calls}
    check(f"the log has the {len(calls)} calls of the catalog, with the name of the reader when it has one, and no agent", names == {"backstage", ""} and not [
        line for line in calls if "agent" in line], names)
    dump = kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "pg_dump", "--username=postgres", "--inserts", "e2e")
    printed = "".join(stage.a2p(*arguments, command=command) for command, *arguments in (
        ("reader", "list"), ("reader", "inspect", "backstage"), ("reader", "inspect", "backstage", "--json"), ("audit", "--json", "--limit", "100000")))
    places = {"the database": dump, "the log": stage.log.read_text(), "the answers": "".join(texts + stage.answers), "what the commands print": printed}
    everything = [*stage.tokens.values(), *stage.former]
    found = [(number, place) for number, token in enumerate(everything) for place, text in places.items() if token in text or token.partition("_")[2] in text]
    check(f"the two tokens of the reader and the others of agents, {len(everything)}, are nowhere: {', '.join(places)}", not found, found)
    found = [(number, place) for number, value in enumerate((data["password"], data["url"])) for place, text in places.items() if value in text]
    check("nor is the password that the attachment delivered", not found, found)
    digests = [hashlib.sha256(token.encode()).hexdigest() for token in (first, reader)]
    found = [line.split()[2] for line in dump.splitlines() for digest in digests if digest in line]
    check("the digests of the two are among the credentials of readers, and in no other table", found == ["public.reader_credential"] * 2, found)
    answers = [json.loads(text) for text in dict.fromkeys(texts) if text]
    wrong = nonconforming("catalog/v1/catalog.json", [["error" if "code" in answer else f"{next(iter(answer))}_answer", answer] for answer in answers])
    check(f"the {len(answers)} different answers of the catalog are valid against its schema", not wrong, wrong[:2000])
    check("which refuses a member that it does not name", nonconforming("catalog/v1/catalog.json", [["capacities_answer", {"capacities": [], "ucp": {}}]]))
    stage.declares("alice", VERSIONS[0])


@contextlib.contextmanager
def portal(stage, token, component):
    """Backstage's test application (backstage/), which reads the catalog of the server with this token. Gives its log."""
    log, own, address = stage.dir / "backstage.log", stage.dir / "backstage.yaml", "http://localhost:7007"
    # JSON is YAML.
    own.write_text(json.dumps({"catalog": {"locations": [{"type": "file", "target": str(component)}]},
                               "a2p": {"schedule": {"frequency": {"seconds": REFRESH}, "timeout": {"seconds": 10}}}}))

    def ready():
        assert process.poll() is None, log.read_text()[-2000:]
        try:
            return request("GET", f"{address}/.backstage/health/v1/readiness", {})[0]
        except OSError:
            return "no answer"
    with socket.socket() as free:
        check("nothing else is at the port of the application", free.connect_ex(("127.0.0.1", 7007)) != 0)
    with log.open("w") as output:
        process = subprocess.Popen(["mise", "exec", "--", "yarn", "start", "--config", "../../app-config.yaml", "--config", str(own)], cwd="backstage", stdout=output,
                                   stderr=output, start_new_session=True, env=os.environ | {"A2P_URL": stage.url, "A2P_READER_TOKEN_FILE": str(token), "NODE_EXTRA_CA_CERTS": str(stage.dir / "tls.crt")})
    try:
        until("the application is ready", lambda status: status == 200, ready, 120)
        yield log
    finally:
        # Yarn and Node start several others.
        os.killpg(process.pid, signal.SIGTERM)
        with contextlib.suppress(subprocess.TimeoutExpired):
            process.wait(20)
        with contextlib.suppress(ProcessLookupError):
            os.killpg(process.pid, signal.SIGKILL)


REFRESH = 30  # how many seconds are between two readings of the catalog by Backstage


def backstage(stage):
    """What Backstage shows of the Capacities, in a browser, with the token of a reader."""
    a, service, x = "namespace.e2e-a", "redis.e2e-orders", "attachment.e2e-orders"
    screenshot = Path("dist/e2e-backstage.png").absolute()
    component, token, texts = stage.dir / "component.yaml", stage.dir / "reader.token", []
    alice = json.loads(stage.a2p("inspect", "alice", "--json"))["id"]

    def yarn(*command, **environment):
        return run("mise", "exec", "--", "yarn", "--cwd", "backstage", *command, env=os.environ | environment)

    def entities():
        """What the catalog of Backstage has of a2p, by kind and name, as a guest reads it."""
        identity = json.loads(request("GET", "http://localhost:7007/api/auth/guest/refresh", {})[1])["backstageIdentity"]["token"]
        status, text, _ = request("GET", "http://localhost:7007/api/catalog/entities", {"Authorization": f"Bearer {identity}"})
        assert status == 200, text
        texts.append(text)
        return {f"{e['kind']} {e['metadata']['name']}": e for e in json.loads(text)
                if e["metadata"]["annotations"].get("backstage.io/managed-by-location") == f"url:{stage.url}/catalog/v1/capacities"}

    def said(entity, name):
        return entity["metadata"]["annotations"].get(f"a2p.chussenot.github.io/{name}")

    def looked(what):
        """What the card shows, which backstage/e2e/capacity.spec.ts checks."""
        yarn("playwright", "test", "e2e/capacity.spec.ts", "--grep", what, "--trace", "off", "--reporter", "line", "--output", str(stage.dir / "playwright"),
             E2E_COMPONENT="e2e", E2E_NAMESPACE=a, E2E_ATTACHMENT=x, E2E_SERVICE=service, E2E_SECRET="a2p-att-cache", E2E_SCREENSHOT=str(screenshot))

    def age():
        """The seconds since the latest observation that Backstage has."""
        return time.time() - max(datetime.fromisoformat(said(e, "observed-at")).timestamp() for key, e in entities().items() if key.startswith("Resource "))

    say("--- the test application")
    run("mise", "run", "backstage-install")
    try:
        run("mise", "exec", "--", "node", "-e", "require('@playwright/test').chromium.launch().then(browser => browser.close())", cwd="backstage")
    except RuntimeError as error:
        raise AssertionError(f"no Chromium starts, which this installs: mise exec -- yarn --cwd backstage playwright install chromium\n{error}") from None
    yarn("build")
    component.write_text(json.dumps({"apiVersion": "backstage.io/v1alpha1", "kind": "Component", "spec": {"type": "service", "lifecycle": "production", "owner": "guests"},
                                     "metadata": {"name": "e2e", "annotations": {"a2p.chussenot.github.io/namespace": "e2e-a"}}}))
    token.touch(0o600)
    token.write_text(stage.a2p("create", "--name", "e2e-portal", "--description", "the end-to-end test", command="reader"))
    stage.former.append(token.read_text())  # to be looked for

    say("--- a namespace, a redis and an attachment")
    stage.declares("alice", VERSIONS[1], kinds={"namespace": {}, "redis": {}, "attachment": {}})
    for wanted in ({a: {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, service: {"plan": "small"}},
                   {x: {"service": service, "namespace": "e2e-a", "alias": "cache", "rotation": 1}}):
        numbers = [stage.submit("alice", "POST", "/capacities", {"kind": i.split(".")[0], "name": i.split(".")[1], "parameters": parameters}) for i, parameters in wanted.items()]
        for number in numbers:
            stage.owner.merge(number)
        for identity in wanted:
            stage.reaches(identity, "ready")

    with portal(stage, token, component) as log:
        wanted = {f"Group {alice}", *(f"Resource {i}" for i in (a, service, x))}
        until("Backstage has a Resource for each, and a Group for their agent", lambda found: found == wanted, lambda: set(entities()), 2 * REFRESH)
        found = entities()
        check("the Group has the name of the agent, and each Resource is owned by it", found[f"Group {alice}"]["spec"]["profile"]["displayName"] == "alice" and all(
            e["spec"]["owner"] == f"group:a2p/{alice}" for key, e in found.items() if key.startswith("Resource ")), found)
        depends = {key: {r["targetRef"] for r in e.get("relations", []) if r["type"] == "dependsOn"} for key, e in found.items()}
        check("the attachment depends on the two others, and they on nothing", depends == {key: set() for key in wanted} | {f"Resource {x}": {f"resource:a2p/{service}", f"resource:a2p/{a}"}}, depends)
        looked("fresh")
        check(f"in a browser, the card of a Component shows its namespace, the attachment and the redis, all ready: {screenshot}", screenshot.stat().st_size)

        say("--- the server is away")
        before = {key: e["metadata"]["annotations"] for key, e in entities().items()}
        check("the server stops with 0", stage.stop() == 0)
        until("Backstage says that it could not read", bool, lambda: "The entities of a2p stay as they were" in log.read_text(), 2 * REFRESH + 10)
        until("the last observation is older than three minutes", lambda old: old == "older", lambda: "older" if age() > 185 else "not yet", 240, 10)
        found = {key: e["metadata"]["annotations"] for key, e in entities().items()}
        check("Backstage still has them all, as it read them last", set(found) == set(before) and {said({"metadata": {"annotations": n}}, "phase") for n in found.values()} == {"ready", None}, found)
        looked("stale")
        say("ok  and the card shows the three as stale")
        stage.start()
        until("they are observed again, and Backstage has it", lambda seen: seen == "fresh", lambda: "fresh" if age() < 90 else "old", 60 + 2 * REFRESH)

        say("--- release")
        for identity in (x, service):
            released(stage, ("alice", identity))
            start = time.monotonic()
            until(f"Backstage has no {identity}", lambda there: not there, lambda: f"Resource {identity}" in entities(), 2 * REFRESH)
            say(f"ok  the Resource {identity} is gone within two refreshes, after {time.monotonic() - start:.0f} s")
        check("the namespace is still there", set(entities()) == wanted - {f"Resource {x}", f"Resource {service}"})
    released(stage, ("alice", a))
    stage.a2p("revoke", "e2e-portal", command="reader")

    say("--- the token")
    files = run("git", "ls-files", "--cached", "--others", "--exclude-standard", "-z").split("\0")
    files = [path for path in map(Path, [*files, *Path("backstage/packages/app/dist").rglob("*")]) if path.is_file()]
    value = token.read_text().removeprefix("a2pr_").encode()
    found = [str(path) for path in files if value in path.read_bytes()]
    check(f"the token of the reader is in none of {len(files)} files of the repository and of the built application", not found, found)
    check("nor in the log of Backstage, nor in an entity", value not in log.read_bytes() and not [1 for text in texts if value.decode() in text])
    stage.declares("alice", VERSIONS[0])


def attachments(stage, of):
    """Follows the pods of the services of a kind while `attached` runs."""
    pods = Pods(stage.dir / f"pods-{of.kind}", f"a2p-{of.prefix}-")
    try:
        attached(stage, pods, of)
    finally:
        pods.close()


def released(stage, *theirs):
    """Releases Capacities, each of an agent, once the registry does not hold it in use any more, and follows them to their end."""
    for agent, identity in theirs:
        numbers = []

        def asked():
            status, answer, _ = stage.call(agent, "POST", f"/capacities/{identity}/release")
            numbers.append(answer.get("receipt", {}).get("change", {}).get("number"))
            return "accepted" if status == 202 else (answer.get("messages") or [answer])[0].get("code")
        seen = until(f"the release of {identity} is accepted", lambda s: s == "accepted", asked, 180, 5)
        say(f"ok  the release of {identity}: {' -> '.join(seen)}")
        stage.owner.merge(numbers[-1])
    for agent, identity in theirs:
        stage.reaches(identity, "released", agent=agent)


def attached(stage, pods, of):
    """A service of a kind, and what attaches a namespace to it: the credential is made, delivered, rotated and ended in the cluster, and the
    server never has it. Two agents."""
    kind, own = of.kind, of.own
    alone = kind == "redis"  # an attachment that Argo CD cannot end proves the attachment, not the service: seven minutes, once
    count = {5: "five", 6: "six", 7: "seven", 8: "eight", 9: "nine"}
    a, b = "namespace.e2e-a", "namespace.e2e-b"
    orders, lost, other = f"{kind}.e2e-orders", f"{kind}.e2e-lost", f"{kind}.e2e-other"
    # The user of the first one is att_default: not the user `default` that a redis has itself.
    x, y, z = f"attachment.{own}", "attachment.e2e-lost", "attachment.e2e-other"
    space, service, user = "a2p-ns-e2e-a", of.namespace("e2e-orders"), f"att_{own}"
    host, keys = f"{kind}.{service}.svc", of.keys
    more = {key: value.format(host=host) for key, value in of.more.items()}
    secret_ = [key for key in ("password", "url") if key in keys]  # those that have the password
    project = f"projects/{stage.project['id']}"
    image = re.search(r"^image: (\S+)", Path(f"platform/{kind}/values.yaml").read_text(), re.M)[1]
    kinds = {"namespace": {}, kind: {}, "attachment": {}}
    ids = {agent: json.loads(stage.a2p("inspect", agent, "--json"))["id"] for agent in ("alice", "bob")}
    delivered, administrators = [], []  # every password that the test read, to look for them
    administrator = {of.administrator} - {""}
    commands, given, printed = Path(f"platform/attachment/files/{kind}.sh").read_text(), [], []  # what `by_hand` runs, each password it gave and all that was said
    started = len(stage.answers)

    def namespace(name):
        return {"kind": "namespace", "name": name, "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}

    def a_service(name, plan="small"):
        return {"kind": kind, "name": name, "parameters": {"plan": plan}}

    def attachment(name, to, into, alias="cache", rotation=1):
        return {"kind": "attachment", "name": name, "parameters": {"service": to, "namespace": into, "alias": alias, "rotation": rotation}}

    def refused(agent, method, path, body=None):
        """The code and the path of a refusal."""
        answer = stage.call(agent, method, path, body)[1]
        message = (answer.get("messages") or [answer])[0]
        return message.get("code"), message.get("path")

    def as_unknown(agent):
        """What the agent gets for the kind, and for a kind that does not exist, of each operation that names one."""
        def asked(kind_):
            return [(status, (answer.get("messages") or [answer])[0].get("code")) for status, answer, _ in (
                stage.call(agent, "POST", "/capacities", a_service("e2e-orders") | {"kind": kind_}),
                stage.call(agent, "GET", f"/capacities/{kind_}.e2e-orders"),
                stage.call(agent, "GET", f"/capacities/{kind_}.e2e-orders/history"),
                stage.call(agent, "PUT", f"/capacities/{kind_}.e2e-orders", {"parameters": {"plan": "small"}}),
                stage.call(agent, "POST", f"/capacities/{kind_}.e2e-orders/release"))]
        return asked(kind), asked("none")

    def requests():
        """How many merge requests GitLab has: a refusal makes none."""
        return len(stage.api("GET", f"{project}/merge_requests?state=all&per_page=100"))

    def written(number):
        """The one file of a merge request, as its branch has it."""
        merge_request = stage.api("GET", f"{project}/merge_requests/{number}")
        (changed,) = stage.diff(number)  # two files are an error
        path, branch = (urllib.parse.quote(part, safe="") for part in (changed["new_path"], merge_request["source_branch"]))
        return changed["new_path"], json.loads(stage.api.status("GET", f"{project}/repository/files/{path}/raw?ref={branch}")[1])

    def others():
        """Every Application but those of the kind and of an attachment, with what defines it."""
        listed = json.loads(kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "json"))["items"]
        return {a["metadata"]["name"]: (a["metadata"]["uid"], a["spec"]) for a in listed if not re.match(rf"a2p-({of.prefix}|att)-", a["metadata"]["name"])}

    def pod(*command):
        """As the pod of the agent's namespace, whose environment is the Secret."""
        return shell(space, "e2e-client", of.USE, *command, limit=("timeout", str(of.patience)))

    def refuses(said):
        """Whether the service refused a password."""
        return re.search(of.wrong, said)

    def login(password, to=host, name=user):
        """From the agent's namespace, with a password that the test types on standard input."""
        return shell(space, "e2e-client", of.LOGIN, to, name, *of.READ, typed=password, limit=("timeout", str(of.patience)))

    def client():
        """A pod of the agent's namespace with the Secret as its environment, made again: a pod reads a Secret at its start."""
        kubectl("delete", "pod", "e2e-client", "-n", space, "--ignore-not-found", "--grace-period=1", "--wait=true")
        kubectl("apply", "-f", "-", input=json.dumps({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "e2e-client", "namespace": space}, "spec": {
            "automountServiceAccountToken": False, "terminationGracePeriodSeconds": 1, "containers": [{
                "name": "client", "image": image, "imagePullPolicy": "IfNotPresent", "command": ["sleep", "86400"],
                "envFrom": [{"secretRef": {"name": "a2p-att-cache"}}],
                # The quota of the namespace admits no pod without them.
                "resources": {"requests": {"cpu": "10m", "memory": "32Mi"}, "limits": {"memory": f"{of.client}Mi"}}}]}}))
        kubectl("wait", "pod/e2e-client", "-n", space, "--for=condition=Ready", "--timeout=120s")

    def holding():
        """A connection that the pod of the agent keeps until the service closes it: a thread, which then ends."""
        held = threading.Thread(target=shell, args=(space, "e2e-client", of.USE, *of.HOLD), kwargs={"limit": ()}, daemon=True)
        held.start()
        until("the pod of the agent holds a connection", lambda users: user in users, lambda: of.connected("e2e-orders"), 30)
        return held

    def credential():
        """The Secret of the first attachment. Its password joins those to look for."""
        data = secret(space, "a2p-att-cache") or {}
        if data.get("password") and data["password"] not in delivered:
            delivered.append(data["password"])
        return data

    def administrator_of(name):
        """The administrator's password, where the pod of a service keeps one, joins those to look for."""
        password = of.password(name)
        if password and password not in administrators:
            administrators.append(password)

    def working(name):
        """The pod of a service, once it is ready."""
        found = get("pod", f"{kind}-0", of.namespace(name)) or {"status": {}}
        return any(c["type"] == "Ready" and c["status"] == "True" for c in found["status"].get("conditions", [])) and found["metadata"]["uid"]

    def replaced(name):
        """The pod of a service is deleted, and its successor works."""
        former = get("pod", f"{kind}-0", of.namespace(name))["metadata"]["uid"]
        kubectl("delete", "pod", f"{kind}-0", "-n", of.namespace(name), "--wait=true", "--timeout=120s")
        until(f"the {kind} {name} has another pod, which is ready", lambda uid: uid and uid != former, lambda: working(name), 180)
        administrator_of(name)

    def job_said(line, times=1, job=f"a2p-att-{own}-", limit=120):
        """Until the log of the jobs of the first attachment, followed while they ran, has this line."""
        until(f"a job says: {line}", bool, lambda: pods.said(job).count(line) >= times, limit)
        say(f"ok  a job said, while it ran: {line}")

    def rotated(rotation):
        """A greater rotation, merged, until the attachment is ready with it. Returns the Secret."""
        stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": attachment(own, orders, "e2e-a", rotation=rotation)["parameters"]}))
        stage.reaches(x, "ready")
        job_said(f"attachment {own}: the rotation {rotation} is delivered to the Secret {space}/a2p-att-cache")
        return credential()

    def by_hand(action, password="", node=""):
        """The chart's file of commands, run as a job runs it, for a user that no attachment has. Returns its exit code and what it said."""
        done = subprocess.run(["kubectl", "--context", CONTEXT, "exec", "-i", "-n", service, f"{kind}-0", "-c", kind, "--", "env", f"NODE={node}", "sh", "-c", commands, f"{kind}.sh",
                               action, "att_e2e-hand", *([host] if action == "login" else [])], input=password, text=True, capture_output=True)
        printed.append(done.stdout + done.stderr)
        return done.returncode, printed[-1].strip()

    def another():
        """A password as a job makes one. It joins those to look for."""
        given.append(secrets.token_hex(32))
        return given[-1]

    def token(account):
        """A token of a ServiceAccount of the service's namespace, as its job has one."""
        made = []

        def make():
            done = subprocess.run(["kubectl", "--context", CONTEXT, "create", "token", account, "-n", service, "--duration=10m"], text=True, capture_output=True)
            made.append(done.stdout.strip())
            return done.returncode
        until(f"a token of {account}", lambda code: code == 0, make, 60)
        return made[-1]

    def deletion(application):
        """What Argo CD says of a deletion that it could not end."""
        status = (get("application", application, "argocd") or {"status": {}})["status"]
        return [c["message"] for c in status.get("conditions", []) if c["type"] == "DeletionError"]

    say("--- versions")
    before = others()
    stage.declares("alice", VERSIONS[1], kinds=kinds)
    stage.a2p("update", "bob", "--policy", stage.policy(kinds=kinds))  # the same kinds: what hides them from bob is its profile
    _, answer, text = stage.call("alice", "GET", "/kinds")
    latest, described = answer, {k["kind"]: k for k in answer["kinds"]}
    plan = described[kind]["parameters"][0]
    check(f"alice, whose profile declares 2026-12-25, finds {kind} with its plans, which can be attached, and attachment",
          negotiated(answer) == VERSIONS[1] and described[kind].get("attachable") is True and "attachment" in described
          and (plan["name"], plan["values"], plan["immutable"]) == ("plan", ["small", "medium"], True)
          and of.plan in plan["description"], text)
    check(f"the kind states its {count[len(of.limits)]} limits", all(limit in described[kind]["description"] for limit in of.limits), described[kind]["description"])
    former = len(stage.answers)
    _, answer, text = stage.call("bob", "GET", "/kinds")
    check("bob, whose profile declares 2026-12-24 only, finds neither", negotiated(answer) == VERSIONS[0] and [k["kind"] for k in answer["kinds"]] == ["namespace"], text)
    hidden, unknown = as_unknown("bob")
    check(f"to bob a {kind} is a kind that does not exist: {hidden}", hidden == unknown and {code for _, code in hidden} <= {"forbidden", "not_found"}, (hidden, unknown))
    check("and it has no Capacity", stage.call("bob", "GET", "/capacities")[1]["capacities"] == [])
    theirs = [json.loads(text) for text in stage.answers[former:]]
    wrong = invalid(VERSIONS[0], theirs)
    check(f"bob's {len(theirs)} answers are valid against the schemas of 2026-12-24", not wrong, wrong)
    check("which refuse what alice is told of the kinds, as the schemas of 2026-12-25 do not", invalid(VERSIONS[0], [latest]) and not invalid(VERSIONS[1], [latest]))

    say(f"--- a namespace, a {kind} and an attachment")
    numbers = {i: stage.submit("alice", "POST", "/capacities", body) for i, body in (
        (a, namespace("e2e-a")), (orders, a_service("e2e-orders")), (lost, a_service("e2e-lost")))[:3 if alone else 2]}
    path, file = written(numbers[orders])
    check(f"the merge request of a {kind} of the plan small has one file, with the numbers of the plan and the owner",
          path == f"platform/a2p-{kind}/e2e-orders.json" and file["spec"]["source"]["helm"]["valuesObject"] == {
              "name": "e2e-orders", "owner": ids["alice"]} | of.values, file)
    made = requests()
    check("an unknown plan is refused", refused("alice", "POST", "/capacities", a_service("e2e-x", "large")) == ("invalid_parameters", "$.parameters.plan"))
    check(f"a {kind} that is not merged cannot be attached", refused("alice", "POST", "/capacities", attachment(own, orders, "e2e-a")) == ("invalid_parameters", "$.parameters.service"))
    found = {to: refused("alice", "POST", "/capacities", attachment(own, to, "e2e-a")) for to in ("cache.e2e-orders", "namespace.e2e-a", "e2e-orders")}
    check("nor what is no id of a kind that can be attached", set(found.values()) == {("invalid_parameters", "$.parameters.service")}, found)
    found = {alias: refused("alice", "POST", "/capacities", attachment(own, orders, "e2e-a", alias)) for alias in ("Cache", "", "a" * 21)}
    check("an alias that is not allowed is refused", set(found.values()) == {("invalid_parameters", "$.parameters.alias")}, found)
    if of.longest:
        long = attachment("a" * (of.longest + 1), orders, "e2e-a")
        check(f"so is the name of an attachment to a {kind} with more than {of.longest} characters, and the refusal says how many it may have",
              refused("alice", "POST", "/capacities", long) == ("invalid_parameters", "$.name")
              and str(of.longest) in stage.call("alice", "POST", "/capacities", long)[1]["messages"][0]["content"])
    check("nothing was written", requests() == made)
    for identity in numbers:
        stage.owner.merge(numbers[identity])
    number = stage.submit("alice", "POST", "/capacities", attachment(own, orders, "e2e-a"))
    path, file = written(number)
    check("the file of the attachment has the eight values, of which none is a credential, and the three finalizers",
          path == f"platform/a2p-attachments/{own}.json" and file["spec"]["source"]["helm"]["valuesObject"] == {
              "name": own, "owner": ids["alice"], "serviceKind": kind, "service": "e2e-orders", "serviceNamespace": service,
              "namespace": "e2e-a", "alias": "cache", "rotation": 1} and len(file["metadata"]["finalizers"]) == 3
          and file["spec"]["syncPolicy"]["retry"]["limit"] == 5, file)
    found = [refused("alice", "POST", f"/capacities/{identity}/release")[0] for identity in (orders, a)]
    check(f"while the attachment is requested, its {kind} and its namespace are in use", found == ["in_use", "in_use"], found)
    stage.reaches(a, "ready")
    stage.reaches(orders, "ready")
    administrator_of("e2e-orders")
    of.works("e2e-orders")
    resources = (get("pod", f"{kind}-0", service)["spec"]["containers"][0]["resources"]["limits"]["memory"],
                 get("pvc", f"data-{kind}-0", service)["spec"]["resources"]["requests"]["storage"], get("namespace", service)["metadata"]["annotations"][OWNER])
    storage = of.values["storageMiB"]
    # Kubernetes writes 1024Mi as 1Gi.
    check(f"its pod may use {of.memory} MiB, its volume claim asks {storage} MiB, and its namespace names its owner",
          resources == (f"{of.memory}Mi", f"{storage}Mi" if storage % 1024 else f"{storage // 1024}Gi", ids["alice"]), resources)

    def the_service():
        """The Application of the service and its pod: the same as before, or not."""
        application = get("application", service, "argocd")
        return application["metadata"]["uid"], application["spec"], get("pod", f"{kind}-0", service)["metadata"]["uid"]
    unchanged = the_service()
    stage.owner.merge(number)
    passed = stage.reaches(x, "ready")
    check("it was not ready before its credential was delivered", passed and not any(p.startswith("ready") for p in passed), passed)
    job_said(f"attachment {own}: the rotation 1 is delivered to the Secret {space}/a2p-att-cache")
    first = credential()
    check(f"the Secret has the {count[len(keys)]} keys: the user {user}, a password of 64 hexadecimal digits and {'the address with both' if of.url else 'no address'}",
          sorted(first) == sorted(keys) and (first["host"], first["port"], first["username"], first["rotation"]) == (host, str(of.port), user, "1") and first.items() >= more.items()
          and re.fullmatch("[0-9a-f]{64}", first["password"]) and first.get("url", "") == of.url.format(user=user, password=first["password"], host=host))
    connections = stage.capacity(orders)["connection"], stage.capacity(x)["connection"]
    check("an inspection says where they are, and no more", connections == (
        {"host": host, "port": of.port}, {"secret": {"namespace": space, "name": "a2p-att-cache", "keys": keys}}), connections)
    of.made("e2e-orders", user)
    whole = [f"{object_} {namespace}/{name}" for namespace, name, objects in ((space, "a2p-att-cache", ("Role", "RoleBinding", "Secret")),
             (service, f"a2p-att-{own}", ("Role", "RoleBinding", "ServiceAccount"))) for object_ in objects]
    until("the cluster has its Secret, its Roles and its ServiceAccount, and its job is gone", lambda found: found == sorted(whole), lambda: left(own), 60)
    say("ok  the cluster has its Secret, its Roles and its ServiceAccount, and its job is gone")

    say("--- a pod of the namespace")
    client()
    check("with the Secret as its environment, it writes a key and reads it", (pod(*of.WRITE), pod(*of.READ)) == ("OK", "v"))
    found = shell(space, "e2e-client", of.ANONYMOUS, limit=("timeout", str(of.patience)))
    check("without a password it is refused", re.match(of.unnamed, found), found)
    check("with the password of nothing too", refuses(login(secrets.token_hex(32))))
    check(f"and its password is not that of the user {own}", refuses(login(first["password"], name=own)))

    say("--- another agent")
    stage.declares("bob", VERSIONS[1], kinds=kinds)
    found = {k["kind"] for k in stage.call("bob", "GET", "/kinds")[1]["kinds"]}
    check(f"bob, whose profile now declares 2026-12-25, finds {kind} and attachment", {kind, "attachment"} <= found, found)
    for number in [stage.submit("bob", "POST", "/capacities", body) for body in (namespace("e2e-b"), a_service("e2e-other"))]:
        stage.owner.merge(number)
    made = requests()
    theirs, absent = (stage.call("bob", "POST", "/capacities", attachment("e2e-other", to, "e2e-b"))[2] for to in (orders, f"{kind}.e2e-none"))
    message = json.loads(theirs)["messages"][0]
    check(f"bob cannot attach to alice's {kind}, and is told what it is told of a {kind} that does not exist, to the byte",
          theirs == absent and (message["code"], message["path"]) == ("invalid_parameters", "$.parameters.service"), (theirs, absent))
    check(f"nor its own {kind} into alice's namespace", refused("bob", "POST", "/capacities", attachment("e2e-other", other, "e2e-a")) == ("invalid_parameters", "$.parameters.namespace"))
    check("nothing was written", requests() == made)

    say("--- rotation")
    check("the same rotation is no change", refused("alice", "PUT", f"/capacities/{x}", {"parameters": attachment(own, orders, "e2e-a")["parameters"]})[0] == "no_change")
    of.leaves("e2e-orders", user, pod)
    held = holding()
    second = rotated(2)
    held.join(of.outlives)
    connected = of.connected("e2e-orders")
    check("the connection that the pod held with the former password is closed", not held.is_alive() and user not in connected, connected)
    check("the Secret has the rotation 2 and another password for the same user", (second["rotation"], second["username"]) == ("2", user) and second["password"] != first["password"])
    check("the former password is refused: the pod read the Secret at its start", refuses(pod(*of.READ)))
    client()
    check("started again, the pod reads the key", pod(*of.READ) == "v")
    of.withstood("e2e-orders", user, login)
    check("a lower rotation is refused", refused("alice", "PUT", f"/capacities/{x}", {"parameters": attachment(own, orders, "e2e-a")["parameters"]}) == ("invalid_parameters", "$.parameters.rotation"))
    check(f"so is another plan for the {kind}", refused("alice", "PUT", f"/capacities/{orders}", {"parameters": {"plan": "medium"}}) == ("invalid_parameters", "$.parameters.plan"))
    check(f"the attachment and its rotation have changed neither the Application of the {kind} nor its pod", the_service() == unchanged)
    replaced("e2e-orders")
    # The nodes learn a moment after it is ready that the Service leads to the successor: what was seen meanwhile is in the log.
    seen = until(f"the {kind} answers after its pod was replaced", lambda said: said == "v", lambda: pod(*of.READ), 15, 1)
    check(f"the pod of the {kind} is deleted: its successor serves the delivered credential and has the key (it said: {seen})", pod(*of.READ) == "v")
    of.on_volume("e2e-orders", user, [second["password"], *administrators[-1:]], delivered + administrators)
    stage.reaches(b, "ready", agent="bob")
    stage.reaches(other, "ready", agent="bob")
    administrator_of("e2e-other")
    found = login(second["password"], to=f"{kind}.{of.namespace('e2e-other')}.svc")
    check(f"the {kind} of another agent refuses the delivered credential", refuses(found), found)

    say("--- in use")
    made = requests()
    for identity in (orders, a):
        _, answer, text = stage.call("alice", "POST", f"/capacities/{identity}/release")
        message = (answer.get("messages") or [{}])[0]
        check(f"the release of {identity} is in_use, can be corrected, and names the attachment",
              (message.get("code"), message.get("severity")) == ("in_use", "recoverable") and x in message["content"], text)
    found = stage.a2p("release", orders, command="capacity", code=1)
    check(f"the administrator's release of the {kind} is refused as well, and names the attachment", "is in use" in found and x in found, found)
    check("a second attachment with the alias of the first, in its namespace, is refused",
          refused("alice", "POST", "/capacities", attachment("e2e-second", orders, "e2e-a")) == ("invalid_parameters", "$.parameters.alias"))
    stage.declares("alice", VERSIONS[0], kinds=kinds)
    status, answer, text = stage.call("alice", "POST", f"/capacities/{a}/release")
    check("with a profile of 2026-12-24 only, alice gets 403 forbidden, which says why and names no attachment",
          (status, answer.get("code")) == (403, "forbidden") and "Other Capacities name this one" in answer["content"] and x not in text, text)
    listed = [c["id"] for c in stage.call("alice", "GET", "/capacities")[1]["capacities"]]
    hidden, unknown = as_unknown("alice")
    check(f"and its {kind} and its attachment are hidden from it, as a kind that does not exist", listed == [a] and hidden == unknown, (listed, hidden, unknown))
    stage.declares("alice", VERSIONS[1], kinds=kinds)
    check("nothing was written", requests() == made)

    say("--- a credential that the service refuses")
    check("the user is dropped by hand", of.drop("e2e-orders", user) and refuses(pod(*of.READ)))
    ended = synchronized(f"a2p-att-{own}")
    check("a synchronization of everything at the same rotation succeeds", ended == "Succeeded", ended)
    job_said(f"attachment {own}: the service refuses the delivered password")
    job_said(f"attachment {own}: the rotation 2 is delivered to the Secret {space}/a2p-att-cache", 2)
    third = credential()
    check("its job delivered another password at the same rotation", third["rotation"] == "2" and third["password"] not in (first["password"], second["password"]))
    client()
    check("which works, and the key is there", pod(*of.READ) == "v")
    stage.reaches(x, "ready")

    say("--- a service that does not answer")
    paused = time.monotonic()
    check(f"the administrator pauses the {kind} for {'a minute' if of.pause == 60 else f'{of.pause} seconds'}", of.silence("e2e-orders", of.pause))
    ended = synchronized(f"a2p-att-{own}")
    check("a synchronization of everything at the same rotation fails", ended in ("Failed", "Error"), ended)
    job_said(f"attachment {own}: the service did not say whether the delivered password works: nothing was altered")
    stage.reaches(x, "degraded")
    time.sleep(max(0, of.pause + 2 - (time.monotonic() - paused)))
    until(f"the pod of the {kind} is ready", bool, lambda: working("e2e-orders"), 60)
    check("the user was not altered: the Secret is as it was, and its password works", credential() == third and pod(*of.READ) == "v")
    ended = synchronized(f"a2p-att-{own}")
    check("the next synchronization succeeds", ended == "Succeeded", ended)
    job_said(f"attachment {own}: the Secret has the rotation 2 and a password that works: nothing to do")
    stage.reaches(x, "ready")
    check("and has changed nothing", credential() == third)

    say("--- a command that the service refuses")
    check("the administrator loses the right to alter a user", of.forbid("e2e-orders"))
    stage.owner.merge(stage.submit("alice", "PUT", f"/capacities/{x}", {"parameters": attachment(own, orders, "e2e-a", rotation=3)["parameters"]}))
    job_said(f"{kind}: the alteration of the user {user} failed")
    job_said(f"attachment {own}: the user {user} did not get a new password")
    said = pods.said("a2p-att-")
    check(f"the {len(said)} lines of the jobs so far name the step that failed, and have no password", not [
        line for line in said if re.search("[0-9a-f]{64}", line) or any(password in line for password in delivered + administrators)])
    check("the Secret is as it was, and its password works", credential() == third and pod(*of.READ) == "v")
    failed = by_hand("alter", another())
    check("the command that gives a user its password, run by hand, fails too, and its output names the step and has no password",
          failed[0] and f"{kind}: the alteration of the user att_e2e-hand failed" in failed[1] and given[-1] not in failed[1], failed[0])
    of.allow("e2e-orders")
    replaced("e2e-orders")
    stage.reaches(x, "ready")
    job_said(f"attachment {own}: the rotation 3 is delivered to the Secret {space}/a2p-att-cache")
    rotation, fourth = 3, credential()
    check(f"once the {kind} accepts the command, Argo CD's next attempt delivers the rotation 3", fourth["rotation"] == "3" and fourth["password"] != third["password"])
    client()

    say("--- the Secret is deleted by hand")
    kubectl("delete", "secret", "a2p-att-cache", "-n", space)

    def repaired():
        data, capacity_ = secret(space, "a2p-att-cache"), stage.capacity(x)
        if data is None:
            return "no Secret"
        if capacity_["phase"] == "ready" and not data.get("password"):
            return "ready, as of before, and a Secret without data"
        return f"{capacity_['phase']}, and a Secret with{'' if data.get('password') else 'out'} data"
    seen = until("Argo CD has made the Secret again", lambda s: s.startswith(("degraded", "ready, and a Secret with data")), repaired, 300)
    say(f"ok  {' -> '.join(seen)}")
    if seen[-1].startswith("degraded"):
        messages = [c["message"] for c in stage.capacity(x)["conditions"]]
        check("Argo CD repaired it alone: the attachment is degraded, and asks for another rotation",
              seen[-1].endswith("without data") and any("Argo CD repaired this attachment without delivering its credential: request another rotation" in m for m in messages), messages)
        rotation += 1
        rotated(rotation)
    else:
        say("ok  Argo CD synchronized everything: its job delivered")
    last = credential()
    client()
    check("it ends with another password, which works", last["rotation"] == str(rotation) and last["password"] != fourth["password"] and pod(*of.READ) == "v")
    refusal = "this namespace does not belong to the owner of the attachment"
    found = [admitted(space, {ATTACHMENT: own, OWNER: ids["bob"]}), admitted(space, {ATTACHMENT: own}),
             admitted("a2p-ns-e2e-b", {ATTACHMENT: own, OWNER: ids["alice"]}), admitted("default", {ATTACHMENT: own, OWNER: ids["alice"]})]
    check("a Secret of an attachment is refused where the namespace has another owner than it, or none, by a text that names no agent",
          all(refusal in said and not any(i in said for i in ids.values()) for said in found), found)
    found = admitted(space, {ATTACHMENT: own, OWNER: ids["alice"]})
    check("and admitted in the namespace of its owner", found == "admitted", found)

    say("--- what the server, a job and the delivered user may do")
    server = (stage.dir / "kubernetes-token").read_text().strip()
    found = [kube(stage, server, "GET", f"/api/v1/namespaces/{space}/secrets{end}") for end in ("/a2p-att-cache", "")]
    check("Kubernetes refuses the server the Secret, and the list of those of the namespace", found == [403, 403], found)
    job = token(f"a2p-att-{own}")
    wanted = {"read its Secret": ("GET", f"/api/v1/namespaces/{space}/secrets/a2p-att-cache", 200),
              "read the pod of its service": ("GET", f"/api/v1/namespaces/{service}/pods/{kind}-0", 200),
              "run a command in it": ("POST", f"/api/v1/namespaces/{service}/pods/{kind}-0/exec?command=true", 400),  # allowed: not as a call without a stream
              "read another Secret": ("GET", f"/api/v1/namespaces/{space}/secrets/e2e-none", 403),
              "list the Secrets of the agent": ("GET", f"/api/v1/namespaces/{space}/secrets", 403),
              "list the Secrets of the service": ("GET", f"/api/v1/namespaces/{service}/secrets", 403),
              "list the pods of the service": ("GET", f"/api/v1/namespaces/{service}/pods", 403),
              "run a command in another pod of the service": ("POST", f"/api/v1/namespaces/{service}/pods/{kind}-1/exec?command=true", 403),
              "run a command in the pod of the agent": ("POST", f"/api/v1/namespaces/{space}/pods/e2e-client/exec?command=true", 403),
              f"run a command in the {kind} of another agent": ("POST", f"/api/v1/namespaces/{of.namespace('e2e-other')}/pods/{kind}-0/exec?command=true", 403)}
    found = {what: kube(stage, job, method, path) for what, (method, path, _) in wanted.items()}
    check(f"the token of the job may do three things, and Kubernetes refuses it the {len(wanted) - 3} others", found == {what: status for what, (_, _, status) in wanted.items()}, found)
    of.may("e2e-orders", user, pod)

    say("--- the commands of a job, by hand")
    of.trace("e2e-orders", True)
    if of.elsewhere:
        failed = by_hand("alter", another(), of.elsewhere)
        check("the one that gives a user its password fails when its tool finds no service, and names the step",
              failed[0] and f"{kind}: the alteration of the user att_e2e-hand failed" in failed[1], failed)
    found = by_hand("drop")
    check("those that end a user succeed for one that was never made", found[0] == 0, found)
    found = [by_hand(action, password) for one, two in [(another(), another())] for action, password in (
        ("alter", one), ("login", one), ("alter", two), ("login", one), ("login", two))]
    check("those that make a user succeed, also for one that exists, which has the second password from then on",
          found == [(0, ""), (0, "ok"), (0, ""), (0, "refused"), (0, "ok")], found)
    if of.login:
        def late(password, alteration=None):
            """Whether a login that began before an alteration and ends after it is let in, and for how many seconds it was held."""
            with forwarded(service, f"{kind}-0", of.port) as address, contextlib.closing(of.login(address, "att_e2e-hand", password)) as steps:
                next(steps)
                begun = time.monotonic()
                assert alteration is None or by_hand("alter", alteration)[0] == 0
                held = time.monotonic() - begun
                try:
                    return next(steps), held
                except OSError:  # closed
                    return False, held
        current = given[-1]
        found = late(current), late(current, another())
        # MySQL ends one by itself after ten seconds.
        check("a login that began with the former password before that command and ends after it is refused, and one without the command between is not",
              [accepted for accepted, _ in found] == [True, False] and found[1][1] < 9, found)
    log = kubectl("logs", f"{kind}-0", "-n", service)
    if of.exists:
        check(f"the {kind} refused to make it twice, and its log says so", of.exists.format(user="att_e2e-hand") in log)
    found = [by_hand("drop"), by_hand("drop"), by_hand("login", given[-1])]
    check("those that end a user succeed for it, and for one already dropped", found == [(0, ""), (0, ""), (0, "refused")] and "att_e2e-hand" not in of.users("e2e-orders"), found)
    log += kubectl("logs", f"{kind}-0", "-n", service)
    if traced := of.trace("e2e-orders", False):
        check(f"meanwhile the {kind} logged every statement: {len(traced.splitlines())} lines", "att_e2e-hand" in traced)
        log += traced
    check(f"what the {len(printed)} commands printed and the log of the {kind} have no password", not [
        1 for password in given + delivered + administrators if password in log or password in "".join(printed)])

    say("--- the other ports of the pod")
    address = get("pod", f"{kind}-0", service)["status"]["podIP"]
    # In the kernel's table: the address and the port in hexadecimal, and 0A for a socket that listens.
    sockets = re.findall(r"^ *\d+: (\w+):(\w{4}) \S+ 0A ", shell(service, f"{kind}-0", "cat /proc/net/tcp*"), re.M)
    inside = {int(number, 16) for at, number in sockets if re.fullmatch("0{24}01000000|(0{16}FFFF0000)?.{6}7F", at)}
    outside = {int(number, 16) for at, number in sockets} - inside
    check(f"it listens on {of.port} only, but for itself: {sorted(inside)}", outside == {of.port}, (outside, sockets))
    found = {port: shell(space, "e2e-client", of.CONNECT, address, str(port)) for port in sorted(inside | {22, 80, 443, 8080, of.port, of.port + 1})}
    check(f"from the pod of the agent, {of.port} is open and the {len(found) - 1} others are refused: {', '.join(str(port) for port in found if port != of.port)}",
          found.pop(of.port) == "open" and all("Connection refused" in said for said in found.values()), found)

    say("--- the passwords")
    places, where = kept(stage, pods)
    found = where(delivered + administrators)
    current = [(delivered.index(last["password"]), f"the Secret {space}/a2p-att-cache, the key {key}") for key in secret_]
    theirs = f" and the {len(administrators)} of the administrators" if administrators else ""
    check(f"of the {len(delivered)} passwords delivered{theirs}, the last one delivered is in the key{'s' if len(secret_) > 1 else ''} "
          f"{' and '.join(secret_)} of the Secret, and none is anywhere else: {places} places", sorted(found) == sorted(current), found)

    say(f"--- release, while the {kind} does not answer")
    held = holding()
    number = stage.submit("alice", "POST", f"/capacities/{x}/release")
    description = stage.api("GET", f"{project}/merge_requests/{number}")["description"]
    check("the merge request says that the credential stops working, and that pods will fail", "the credential stops working, and the pods that use it will fail" in description, description)
    stage.owner.merge(number)
    # Longer than the 120 seconds that the job may take.
    paused = time.monotonic()
    check(f"the administrator pauses the {kind} for 150 seconds", of.silence("e2e-orders", 150))
    until("Argo CD deletes the Application of the attachment", bool, lambda: bool((get("application", f"a2p-att-{own}", "argocd") or {"metadata": {}})["metadata"].get("deletionTimestamp")), 180)
    found = admitted(space, {ATTACHMENT: own, OWNER: ids["alice"]})
    check("meanwhile a Secret of the attachment is refused, as a repair would be", "its Application is being deleted" in found, found)
    found = [admitted(space, {ATTACHMENT: "e2e-none", OWNER: ids["alice"]}), admitted(space, {ATTACHMENT: own, OWNER: ids["alice"], "argocd.argoproj.io/hook": "PostDelete"})]
    check("one of another attachment is admitted, and so is what the job that ends it needs", found == ["admitted", "admitted"], found)
    job_said(f"attachment {own}: the user {user} could not be dropped", job=f"a2p-att-0end-{own}", limit=240)
    until("Argo CD has the error", bool, lambda: bool(deletion(f"a2p-att-{own}")), 120)
    answer = stage.capacity(x)
    check("the attachment is releasing, and Argo CD's own error stays in Argo CD", answer["phase"] == "releasing" and "PostDelete" not in json.dumps(answer), answer)
    end = token(f"a2p-att-0end-{own}")
    found = [kube(stage, end, "GET", f"/api/v1/namespaces/{service}/pods/{kind}-0"), kube(stage, end, "GET", f"/api/v1/namespaces/{space}/secrets/a2p-att-cache"),
             kube(stage, end, "POST", f"/api/v1/namespaces/{service}/pods/{kind}-1/exec?command=true")]
    check("the token of the job that ends it reads the pod of the service, and no Secret, and runs nothing in another pod", found == [200, 403, 403], found)
    stage.reaches(x, "released", 900)
    took = time.monotonic() - paused
    check(f"it ended by itself, {took:.0f} s after the pause began", took > 150, took)
    job_said(f"attachment {own}: the user {user} is dropped", job=f"a2p-att-0end-{own}")
    check("its Secret, its Roles, its ServiceAccounts and its jobs are gone", left(own) == [] and get("application", f"a2p-att-{own}", "argocd") is None, left(own))
    check("the last password is refused: in the pod that had it, and typed", refuses(pod(*of.READ)) and refuses(login(last["password"])))
    until("the connection that the pod held is closed", lambda alive: not alive, held.is_alive, 60)
    say("ok  the connection that the pod held is closed")
    connected, users = of.connected("e2e-orders"), of.users("e2e-orders")
    check(f"the {kind} has no connection of that user, no such user, and its key", user not in connected and administrator <= set(connected)
          and user not in users and administrator <= set(users) and of.admin("e2e-orders", *of.READ) == "v", (connected, users))
    of.gone("e2e-orders", user)
    replaced("e2e-orders")
    users = of.users("e2e-orders")
    check(f"the pod of the {kind} is deleted: the last password is still refused, and the key still there",
          refuses(login(last["password"])) and user not in users and administrator <= set(users) and of.admin("e2e-orders", *of.READ) == "v", users)
    with ThreadPoolExecutor() as pool:
        # The namespace exists until the end: the policy is asked before.
        repair = pool.submit(until, f"the cluster refuses the namespace of the {kind} while its Application is being deleted", lambda said: "its Application is being deleted" in said,
                             lambda: made_again(service, ids["alice"]), RELEASED + 180, 0.2)
        released(stage, ("alice", orders))
    say(f"ok  meanwhile the cluster refused to make its namespace, as a repair would: {repair.result()[-1][-60:]}")
    check(f"the {kind} is released: its Application and its namespace are gone", get("application", service, "argocd") is None and get("namespace", service) is None)
    until("the cluster has no volume that was its own, within a minute", lambda volumes: not volumes, lambda: [
        v["metadata"]["name"] for v in json.loads(kubectl("get", "pv", "-o", "json"))["items"] if v["spec"].get("claimRef", {}).get("namespace") == service], 60)
    say("ok  the cluster has no volume that was its own")

    if alone:
        say("--- an attachment that Argo CD cannot end")
        stage.reaches(lost, "ready")
        # The policy is asked for the kind of the request: an agent that may not request a service any more attaches to the one it has.
        stage.a2p("update", "alice", "--policy", stage.policy(kinds={"namespace": {}, "attachment": {}}))
        number = stage.submit("alice", "POST", "/capacities", attachment("e2e-lost", lost, "e2e-a", "lost"))
        stage.a2p("update", "alice", "--policy", stage.policy(kinds=kinds))
        stage.owner.merge(number)
        stage.reaches(y, "ready")
        file = urllib.parse.quote(f"platform/a2p-{kind}/e2e-lost.json", safe="")
        stage.api("DELETE", f"{project}/repository/files/{file}", {"branch": "main", "commit_message": "chore: by hand"})
        say("    the owner took the file of its redis off main")
        until("Argo CD has removed that redis", bool, lambda: get("application", of.namespace("e2e-lost"), "argocd") is None and get("namespace", of.namespace("e2e-lost")) is None, RELEASED)
        found = refused("alice", "POST", f"/capacities/{lost}/release")[0]
        check("for its agent, that redis is already released", found == "already_released", found)
        stage.owner.merge(stage.submit("alice", "POST", f"/capacities/{y}/release"))
        until(f"{y} is releasing", lambda phase: phase == "releasing", lambda: stage.capacity(y)["phase"], 180)
        since = time.monotonic()
        stage.owner.merge(stage.submit("bob", "POST", "/capacities", attachment("e2e-other", other, "e2e-b")))
        stage.reaches(z, "ready", agent="bob")
        theirs = secret("a2p-ns-e2e-b", "a2p-att-cache") or {}
        check("meanwhile an attachment of bob is requested and becomes ready, with its credential", sorted(theirs) == sorted(keys) and theirs["username"] == "att_e2e-other")
        application = get("application", "a2p-att-e2e-lost", "argocd") or {"metadata": {}}
        found = stage.capacity(y)["phase"], bool(application["metadata"].get("deletionTimestamp")), refused("alice", "POST", f"/capacities/{a}/release")[0]
        check(f"after {time.monotonic() - since:.0f} s, alice's is still releasing, its Application is still there, and its namespace is in use", found == ("releasing", True, "in_use"), found)
        # Argo CD first ends the retries of the repair that it began when the redis went: sixteen minutes at most.
        error = until("Argo CD has tried to end it", bool, lambda: deletion("a2p-att-e2e-lost"), 1080, 10)[-1][0]
        found = stage.capacity(y)["phase"], refused("alice", "POST", f"/capacities/{a}/release")[0]
        check(f"after {time.monotonic() - since:.0f} s Argo CD cannot make the job that ends it, and it stays releasing: {error[:160]}", found == ("releasing", "in_use"), found)
        say(f"    the operator finds this left of it: {left('e2e-lost')}")
        kubectl("delete", "secret,role,rolebinding", "a2p-att-lost", "-n", space, "--ignore-not-found")
        kubectl("patch", "application", "a2p-att-e2e-lost", "-n", "argocd", "--type=merge", "--patch", '{"metadata":{"finalizers":null}}')
        say("    the operator removed it, and then the finalizers of the Application")
        stage.reaches(y, "released")
        check("nothing of it is left", left("e2e-lost") == [] and get("application", "a2p-att-e2e-lost", "argocd") is None, left("e2e-lost"))

    say("--- release")
    if alone:
        released(stage, ("bob", z))
        users = of.users("e2e-other")
        check(f"the {kind} of bob has no user of its attachment any more", of.administrator in users and not [u for u in users if u.startswith("att_")], users)
    released(stage, ("alice", a), ("bob", other), ("bob", b))
    for name in (space, "a2p-ns-e2e-b", of.namespace("e2e-other")):
        check(f"{name} is gone", get("namespace", name) is None)
    parents = {name: get("application", name, "argocd")["status"] for name in (f"a2p-{kind}", "a2p-attachments")}
    check(f"the last ones are gone, and a2p-{kind} and a2p-attachments have no error", all(
        status["health"]["status"] == "Healthy" and not status.get("conditions") for status in parents.values()), {name: status.get("conditions") for name, status in parents.items()})
    check("no other Application has changed", others() == before)
    places, where = kept(stage, pods)
    found = where(delivered + administrators)
    check(f"none of the {len(delivered) + len(administrators)} passwords is anywhere now: {places} places", not found, found)
    found = where(given)
    check(f"nor is one of the {len(given)} that the test gave by hand", not found, found)
    for agent in ("alice", "bob"):
        stage.declares(agent, VERSIONS[0])
    theirs = {version: [] for version in VERSIONS}
    for answer in map(json.loads, stage.answers[started:]):
        # An error has no envelope: it is the same in both.
        for version in [negotiated(answer)] if "ucp" in answer else VERSIONS:
            theirs[version].append(answer)
    for version, answers in theirs.items():
        wrong = invalid(version, answers)
        check(f"the {len(answers)} answers of this scenario in {version} are valid against its schemas", not wrong, wrong[:2000])


@dataclass(frozen=True)
class Cloud:
    """What a module of Crossplane has of its own cloud, with a placement in an account there that is nobody's."""
    key: str
    name: str
    account: str
    region: str
    arguments: tuple  # of scripts/placement.sh, after the account
    member: dict  # what the placement says to the module, beside the charts
    settings: dict  # of a storage
    kinds: dict  # what the charts make, by the names that Kubernetes has for them. The first one is what the others need
    access: str  # the name of what an access makes, which only reads
    identity: tuple  # the ServiceAccount that the cloud trusts, its namespace, and who can make a token of it

    @property
    def placement(self):
        return f"{self.key}-e2e"

    @property
    def place(self):
        return f"a2p-place-{self.placement}"

    @property
    def jobs(self):
        return f"a2p-jobs-{self.placement}"

    @property
    def group(self):
        return f"{self.key}.m.upbound.io"

    @property
    def every(self):
        return sorted(sum(self.kinds.values(), []))


AWS = Cloud("aws", "AWS", "123456789012", "eu-west-1", ("https://oidc.example.com/a2p",), {}, {"expire_noncurrent_days": 30}, {
    "object-storage": [f"{plural}.s3.aws.m.upbound.io" for plural in (
        "buckets", "bucketownershipcontrols", "bucketpublicaccessblocks", "bucketserversideencryptionconfigurations", "bucketversionings", "bucketlifecycleconfigurations")],
    "access": [f"{plural}.iam.aws.m.upbound.io" for plural in ("roles", "rolepolicies")],
}, "a2p-acc-{}", ("a2p-crossplane", "a2p-place-aws-e2e", ["crossplane-system:provider-aws-s3", "crossplane-system:provider-aws-iam"]))
NUMBER = "123456789012"  # of the project, which is all that a bucket of Google says of it
PODS = f"//iam.googleapis.com/projects/{NUMBER}/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster"
# Here the provider is trusted itself, whose token comes with its pod: nobody makes one.
GOOGLE = Cloud("gcp", "Google", "a2p-e2e-nobody", "europe-west1", (NUMBER, PODS), {"number": NUMBER, "audience": PODS}, {"expire_noncurrent_days": 30, "soft_delete_days": 7}, {
    "object-storage": ["buckets.storage.gcp.m.upbound.io"], "access": ["bucketiammembers.storage.gcp.m.upbound.io"],
}, "a2p-acc-{}-read-only", ("provider-gcp-storage", "crossplane-system", []))


def requested_in_a_cloud():
    """The Applications of the Capacities that are in an account."""
    return [name for name in kubectl("get", "applications.argoproj.io", "-n", "argocd", "-o", "name").split() if re.search(r"/a2p-(os|acc)-", name)]


def installed_by(provider):
    return sorted(name.removeprefix("customresourcedefinition.apiextensions.k8s.io/") for name in kubectl("get", "crd", "-o", "name").split() if name.endswith(provider))


def gone_from(cloud, name=""):
    """Takes the finalizer off what is being deleted, as Crossplane does once the cloud says that it has it no more. Here nobody says so."""
    for one in json.loads(kubectl("get", ",".join(cloud.every), "-n", cloud.place, "-o", "json"))["items"]:
        if "deletionTimestamp" in one["metadata"] and name in one["metadata"]["name"]:
            group = one["apiVersion"].split("/")[0]
            try:
                kubectl("patch", f"{one['kind'].lower()}.{group}", one["metadata"]["name"], "-n", cloud.place, "--type=merge", "-p", '{"metadata":{"finalizers":null}}')
            except RuntimeError as err:
                if "(NotFound)" not in str(err):  # Crossplane ends by itself what it does not delete in the cloud, as the settings of a bucket
                    raise


@contextlib.contextmanager
def placement_in(stage, cloud):
    """A placement of Crossplane's module for a cloud, added and taken away by commits on main as an operator does it. Its account is nobody's.
    Gives commit(message, files), and the commit whose charts it has."""
    check(f"the platform has nothing of {cloud.name}", installed_by(cloud.group) == [] and get("namespace", cloud.place) is None, installed_by(cloud.group))
    tree = stage.dir / cloud.key
    run("git", "clone", "--quiet", "--shared", "--no-checkout", ".", str(tree))

    def newest():
        """The tree is as main is."""
        commit = run("scripts/gitlab.sh", "main").strip()
        run("git", "-C", str(tree), "checkout", "--quiet", "--force", "--detach", commit)
        return commit

    def files():
        return {str(f.relative_to(tree)): f.read_text() for top in ("platform", "capacity") for f in (tree / top).rglob("*") if f.is_file() and not f.is_symlink()}

    def there(name):
        found = get("application", name, "argocd")
        return found and (found.get("status", {}).get("sync", {}).get("status"), found.get("status", {}).get("health", {}).get("status"))

    def written():
        run("scripts/placement.sh", f"crossplane-{cloud.key}", cloud.placement, cloud.account, *cloud.arguments, env=os.environ | {"A2P_ROOT": str(tree)})
        return {path: content for path, content in files().items() if before.get(path) != content}
    newest()
    before = files()
    stage.commit("feat: trust the pods of the cluster", written())
    charts = newest()
    added = written()
    packages = [p for p in run(str(tree / "scripts/platform.sh"), "packages").split() if cloud.key in p]
    applications = (f"{cloud.key}-provider", f"placement-{cloud.placement}", f"a2p-placement-{cloud.placement}")
    try:
        run("scripts/platform.sh", "load", str(tree))
        say(f"    the {len(packages)} packages are served")
        stage.commit(f"feat: add the placement {cloud.placement}", added)
        for name in applications:
            until(f"{name} is synced and healthy", lambda s: s == ("Synced", "Healthy"), lambda: there(name), 900, 5)
        yield stage.commit, charts
    finally:
        # In this order: Argo CD cannot remove what a chart made without the project, nor the configuration of a provider without the provider.
        listed = stage.api("GET", f"projects/{stage.project['id']}/repository/tree?ref=main&recursive=true&per_page=100&path=capacity")
        stage.commit("chore: end what is left", {f["path"]: None for f in listed if f["path"].startswith(f"capacity/crossplane-{cloud.key}/{cloud.placement}/") and f["path"].endswith(".json")})

        def left():
            if set(cloud.every) <= set(installed_by(cloud.group)):
                gone_from(cloud)
            return requested_in_a_cloud()
        until("nothing is left in the placement", lambda names: not names, left, 600)
        provider = f"platform/apps/{cloud.key}-provider.yaml"
        stage.commit(f"revert: take the placement {cloud.placement} away", {path: before.get(path) for path in added if path != provider})
        until("its Applications are gone", lambda found: found == [None, None], lambda: [there(name) for name in applications[1:]], 300)
        stage.commit(f"revert: take what is for {cloud.name} away", {provider: None})
        until("the providers are gone", lambda found: found == (None, []), lambda: (there(applications[0]), installed_by(cloud.group)), 600, 5)
        # No commit removes these: what is in them stands for what is in the cloud, or proves that it is gone.
        kubectl("delete", "namespace", cloud.place, cloud.jobs, "--ignore-not-found", "--timeout=120s")
        address = re.search(r"rewriteImage:\s+prefix: (\S+)/", (tree / "platform/gitlab-provider/imageconfig.yaml").read_text())[1]
        for package in packages:
            here = package.replace("xpkg.crossplane.io", address)
            for command in ("docker", "rmi", package, here), ("docker", "exec", f"{CONTEXT.removeprefix('kind-')}-control-plane", "crictl", "rmi", here):
                subprocess.run(command, capture_output=True)  # hundreds of MB in three places; one that is not there is no failure


def crossplane_offline(stage, cloud):
    """Crossplane's providers for a cloud, and no cloud: the account of the placement does not exist, and a pod of the local cluster reaches nothing outside. What the
    cluster does by itself is real: who may do what, what is written down, and what a2p says when the cloud does not answer. What the cloud would do, this does not show."""
    path, storage, lost, access = "/capacities", "object-storage.e2e-s", "object-storage.e2e-l", "access.e2e-a"

    def wanted(identity, **parameters):
        kind, name = identity.split(".")
        return {"kind": kind, "name": name, "parameters": parameters}

    def shown(identity):
        return [json.loads(line) for line in stage.a2p("show", identity, "--json", command="capacity").splitlines()][-1]

    def file_of(identity):
        return f"capacity/crossplane-{cloud.key}/{cloud.placement}/{identity.replace('.', '/')}.json"

    def on_main(identity):
        return stage.api.status("GET", f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote(file_of(identity), safe='')}/raw?ref=main")[1]

    def written(uid):
        """What the cluster wrote down of a Capacity."""
        return (get("configmap", f"a2p-{uid}", cloud.jobs) or {"data": {}})["data"].get("state")

    def managed(identity):
        kind, name = identity.split(".")
        return [get(plural, (cloud.access if kind == "access" else "a2p-os-{}").format(name), cloud.place) for plural in cloud.kinds[kind]]

    def first_job(name):
        """The job before the synchronization of an Application, and what became of it."""
        operation = (get("application", name, "argocd") or {}).get("status", {}).get("operationState", {})
        return [(r["name"], r.get("hookPhase")) for r in operation.get("syncResult", {}).get("resources", []) if r.get("hookType") == "PreSync"]

    def made(identity, **parameters):
        """It is on main and in the cluster, and the cloud does not answer."""
        number = stage.submit("alice", "POST", path, wanted(identity, **parameters))
        files = [f["new_path"] for f in stage.diff(number)]
        check(f"the merge request has the file {file_of(identity)} alone", files == [file_of(identity)], files)
        stage.owner.merge(number)
        uid = shown(identity)["uid"]
        if cloud is GOOGLE and identity == access:
            # Names of buckets are those of the whole world: a grant could be on that of a stranger.
            job = f"a2p-acc-{identity.split('.')[1]}", [(f"a2p-begin-{uid}", "Running")]
            until("the job before the synchronization runs", lambda jobs: jobs == job[1], lambda: first_job(job[0]), 300)
            time.sleep(20)  # it looks every 5 seconds
            now = stage.phase(identity)
            check(f"no grant is made while Google has not said whose the bucket is, and a2p says {now}",
                  first_job(job[0]) == job[1] and not any(managed(identity)) and now.startswith("provisioning (executing)"), (first_job(job[0]), managed(identity)))
            bucket = managed(storage)[0]
            read = {"projectNumber": int(NUMBER), "labels": bucket["spec"]["forProvider"]["labels"]}
            kubectl("patch", cloud.kinds["object-storage"][0], bucket["metadata"]["name"], "-n", cloud.place, "--subresource=status", "--type=merge", "-p", json.dumps({"status": {"atProvider": read}}))
            say("    the provider has read the bucket: written by hand, as nobody answers it")
        seen = stage.reaches(identity, "degraded (provider_error)", 420)
        check(f"{identity} was never ready, nor drifted", not any(phase.startswith(("ready", "drifted")) for phase in seen), seen)
        found = managed(identity)
        check(f"Crossplane has {identity} whole, {len(found)} in number, and can end nothing of it without an answer of {cloud.name}",
              all(one and one["metadata"]["finalizers"] == ["finalizer.managedresource.crossplane.io"] for one in found), found)
        synced = next(c for c in found[0]["status"]["conditions"] if c["type"] == "Synced")
        check(f"because {cloud.name} does not answer: {synced['message'][:160]}", synced["status"] == "False", synced)
        until("the cluster wrote down that it has it", lambda state: state == "made", lambda: written(uid), 120)  # a job does, and the provider can fail before
        return uid

    def released(identity, uid):
        """The merge alone is no end, and neither is an execution that went well: the cloud has to say so."""
        stage.owner.merge(stage.submit("alice", "POST", f"{path}/{identity}/release"))
        seen = stage.reaches(identity, "failed (release_failed)", 420)
        check(f"{identity} was never released", not any(phase.startswith("released") for phase in seen), seen)
        check(f"{identity} waits for {cloud.name}", all(one and "deletionTimestamp" in one["metadata"] for one in managed(identity)[:1]) and written(uid) == "made", (managed(identity), written(uid)))
        until("nothing is in the cluster any more", lambda left: not left, lambda: gone_from(cloud, identity.split(".")[1]) or [n for n in requested_in_a_cloud() if n.endswith(identity.split(".")[1])], 300)

    with placement_in(stage, cloud) as (commit, charts):
        say("--- a place in an account")
        active = [name for name in installed_by(cloud.group) if name.split(".", 1)[1] != cloud.group]  # those are the configurations
        check("only what the charts make is active", active == cloud.every, active)
        # Not the definitions of GitLab: a kind that was active once stays so, as in a cluster from before these policies.
        policies = json.loads(kubectl("get", "managedresourceactivationpolicies", "-o", "json"))["items"]
        named = sorted(name for policy in policies for name in policy["spec"]["activate"])
        check("and no policy activates anything else, of any provider", named == sorted([GROUPS, *active]), named)

        def refusal(*command, typed=None):
            done = subprocess.run(["kubectl", "--context", CONTEXT, *command], input=typed, text=True, capture_output=True)
            return (done.stderr or done.stdout).strip() if done.returncode else ""  # can-i says no on its output
        account, home, makers = cloud.identity
        providers = [name.removeprefix("serviceaccount/") for name in kubectl("get", "serviceaccounts", "-n", "crossplane-system", "-o", "name").split() if cloud.key in name]
        them = [*(f"crossplane-system:{name}" for name in providers), "a2p:server", f"{cloud.jobs}:record", "gitlab-runner:default"]

        def may(*what):
            return [who for who in them if not refusal("auth", "can-i", *what, "-n", home, "--as", f"system:serviceaccount:{who}")]
        can = may("create", f"serviceaccounts/{account}", "--subresource=token")
        check(f"a token of {account}, whom {cloud.name} trusts, is made by {' and '.join(makers) or 'nobody'}", len(them) > 4 and sorted(can) == sorted(makers), (them, can))
        can = may("create", "pods")
        check("and nobody runs a pod that has one", not can, can)
        pod = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "thief", "namespace": cloud.place},
               "spec": {"serviceAccountName": account if home == cloud.place else "default", "containers": [{"name": "x", "image": "x"}]}}
        said = refusal("create", "--dry-run=server", "-f", "-", typed=json.dumps(pod))
        check(f"no pod at all can run in the place: {said[-120:]}", "exceeded quota: nothing-runs" in said, said)
        for who in "a2p:server", f"{cloud.jobs}:record":
            can = [what for what in ("get secrets", "create secrets", f"patch {cloud.kinds['object-storage'][0]}", f"delete {cloud.kinds['access'][0]}", f"patch providerconfigs.{cloud.group}")
                   if not refusal("auth", "can-i", *what.split(), "-n", cloud.place, "--as", f"system:serviceaccount:{who}")]
            check(f"{who} changes nothing there and reads no Secret", not can, can)

        # The policy on Applications pins the charts. Behind it is the project: this one is of the platform, so that no policy looks at it.
        forged = {"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": {"name": "e2e-forged", "namespace": "argocd"}, "spec": {
            "project": f"a2p-{cloud.placement}", "destination": {"server": "https://kubernetes.default.svc"}, "syncPolicy": {"automated": {}},
            "source": {"repoURL": SOURCE, "targetRevision": "main", "path": f"platform/placement-{cloud.key}", "helm": {"valuesObject": {"placement": cloud.placement, "account": "999999999999"}}}}}
        configuration = get(f"providerconfigs.{cloud.group}", "place", cloud.place)["spec"]
        commit("feat: give the placement another account", {"platform/apps/e2e-forged.yaml": json.dumps(forged, indent=2)})

        def said_of_it():
            status = (get("application", "e2e-forged", "argocd") or {}).get("status", {})
            return sorted({r["kind"] for r in status.get("operationState", {}).get("syncResult", {}).get("resources", []) if "not permitted in project" in r.get("message", "")})
        refused = until("the project refuses the configuration of a provider", lambda kinds: "ProviderConfig" in kinds, said_of_it, 300)[-1]
        now = get(f"providerconfigs.{cloud.group}", "place", cloud.place)["spec"]
        check(f"the project of the placement refuses {', '.join(refused)}, and the account is the same", now == configuration and cloud.account in json.dumps(now), (configuration, now))
        commit("revert: give the placement another account", {"platform/apps/e2e-forged.yaml": None})

        say(f"--- what is requested there, without an answer of {cloud.name}")
        module = f"crossplane-{cloud.key}"
        stage.config |= {
            "placements": [{"name": cloud.placement, "provider": cloud.key, "account": cloud.account, "region": cloud.region, "residency": "eu", "environment": "development",
                            module: {"project": f"a2p-{cloud.placement}", "repository": SOURCE, "revision": charts} | cloud.member}],
            "offerings": [{"kind": "object-storage", "plan": "standard", "module": module, "placements": [cloud.placement], "description": "Private, encrypted", "settings": cloud.settings},
                          {"kind": "access", "module": module, "placements": [cloud.placement], "description": "For workloads"}]}
        stage.restart()
        stage.declares("alice", VERSIONS[-1], placements=["local", cloud.placement], kinds={"namespace": {}, "object-storage": {"values": {"plan": ["standard"]}}, "access": {}})
        bob = next(a["id"] for a in map(json.loads, stage.a2p("list", "--json").splitlines()) if a["name"] == "bob")
        stage.owner.merge(stage.submit("alice", "POST", path, wanted("namespace.e2e-p", cpu_millicores=500, memory_mib=512, pods=5)))
        uid = made(storage, plan="standard")
        text = stage.call("alice", "GET", f"{path}/{storage}")[2]
        check("alice does not read where it is", not any(word in text for word in (cloud.placement, cloud.account, *cloud.member.values())), text)
        stage.reaches("namespace.e2e-p", "ready")
        grant = made(access, service=storage, namespace="e2e-p", service_account="app", role="read-only")

        say("--- GitLab is restored to a time before them")
        kubectl("scale", "statefulset", "argocd-application-controller", "-n", "argocd", "--replicas=0")
        kubectl("wait", "--for=delete", "pod", "--selector=app.kubernetes.io/name=argocd-application-controller", "-n", "argocd", "--timeout=120s")
        names = {storage: "a2p-os-e2e-s", access: "a2p-acc-e2e-a"}
        before = {i: (on_main(i), get("application", name, "argocd")) for i, name in names.items()}
        commit("chore: an older main", {file_of(i): None for i in names})
        said = run("scripts/gitlab.sh", "missing").splitlines()
        check(f"the comparison names {' and '.join(said)}", sorted(said) == sorted(map(file_of, names)), said)
        back = {}
        for i, (_, application) in before.items():
            back[i] = json.loads(application["metadata"]["annotations"][APPLIED])
            del back[i]["metadata"]["annotations"][TRACKING]
        check("the cluster has their files", all(back[i] == json.loads(before[i][0]) for i in names), back)
        commit("fix: put back what the older main lacks", {file_of(i): json.dumps(content, indent=2) for i, content in back.items()})
        kubectl("scale", "statefulset", "argocd-application-controller", "-n", "argocd", "--replicas=1")
        main = stage.main()
        until("Argo CD runs again and has read main", lambda revision: revision == main, lambda: argo(f"a2p-placement-{cloud.placement}")[0], 300)
        for i, name in names.items():
            after = get("application", name, "argocd")["metadata"]
            check(f"{i} is the same", after["uid"] == before[i][1]["metadata"]["uid"] and "deletionTimestamp" not in after, after)
            stage.reaches(i, "degraded (provider_error)")

        say("--- a file that a2p would not have written")
        forged = json.loads(on_main(access))
        other = "cap-" + secrets.token_hex(16)
        forged["metadata"]["name"] = "a2p-acc-e2e-f"
        forged["metadata"]["annotations"][OWNER] = bob
        forged["spec"]["source"]["helm"]["valuesObject"] |= {"name": "e2e-f", "uid": other, "owner": bob}
        commit("feat: an access of bob to the storage of alice", {file_of("access.e2e-f"): json.dumps(forged, indent=2)})
        until("the job before the synchronization refuses it", lambda jobs: jobs == [(f"a2p-begin-{other}", "Failed")], lambda: first_job("a2p-acc-e2e-f"), 300)
        check("it makes nothing, and nothing is written down", not any(managed("access.e2e-f")) and written(other) is None, managed("access.e2e-f"))
        commit("revert: an access of bob to the storage of alice", {file_of("access.e2e-f"): None})
        until("Argo CD has removed its Application", lambda names: "application.argoproj.io/a2p-acc-e2e-f" not in names, requested_in_a_cloud, 600)
        check("nor is an end", written(other) is None)

        say("--- the releases")
        found = stage.outcome("alice", "POST", f"{path}/{storage}/release")
        check("the storage is not released before its access", found == "in_use", found)
        for identity, one in (access, grant), (storage, uid):
            released(identity, one)
            stage.reaches(identity, "released")
            check("the cluster wrote down that it has ended", written(one) == "ended", written(one))

        say("--- a cluster that was built again, with a release under way")
        uid, content = made(lost, plan="standard"), on_main(lost)
        # As long as it tries again, its jobs write down once more what they made.
        until("Argo CD has given up the creation", lambda phase: phase == "Failed", lambda: get("application", "a2p-os-e2e-l", "argocd")["status"]["operationState"]["phase"], 600)
        kubectl("delete", "configmap", f"a2p-{uid}", "-n", cloud.jobs)  # all that a new cluster lacks beside what Git brings back
        stage.owner.merge(stage.submit("alice", "POST", f"{path}/{lost}/release"))
        until("nothing is in the cluster any more", lambda left: not left, lambda: gone_from(cloud) or requested_in_a_cloud(), 420)
        stage.reaches(lost, "failed (release_failed)")
        said = [c["message"] for c in stage.capacity(lost)["conditions"]]
        check("that nothing is there is no proof", any("never had it whole" in message for message in said) and written(uid) is None, said)
        commit("fix: put the storage back, so that its release can be carried out", {file_of(lost): content})
        until("the cluster has it again", lambda state: state == "made", lambda: written(uid), 300)
        commit("fix: release the storage", {file_of(lost): None})
        until("nothing is in the cluster any more", lambda left: not left, lambda: gone_from(cloud) or requested_in_a_cloud(), 420)
        stage.reaches(lost, "released")
        stage.owner.merge(stage.submit("alice", "POST", f"{path}/namespace.e2e-p/release"))
        stage.reaches("namespace.e2e-p", "released")


def no_secret_in_the_database(stage):
    """Whatever the scenarios did: only digests."""
    dump = kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "pg_dump", "--username=postgres", "--inserts", "e2e")
    looked = [*stage.tokens.values(), *stage.former, *stage.keys, *((stage.dir / f).read_text().strip() for f in ("gitlab-token", "kubernetes-token"))]
    check(f"none of {len(looked)} tokens and keys is in the database", "INSERT INTO public.event" in dump and not [s for s in looked if s in dump or s.encode().hex() in dump])


FAR = "a2p-far"  # the second cluster of `clusters`


def far(*arguments, **options):
    return run("kubectl", "--context", f"kind-{FAR}", *arguments, **options)


def far_has(kind, name, namespace="argocd"):
    text = far("get", kind, name, "-n", namespace, "--ignore-not-found", "-o", "json")
    return json.loads(text) if text else None


@contextlib.contextmanager
def cluster_far(stage):
    """Another cluster with the placement `far`: an Argo CD of its own, and a runner whose jobs have the rights there. It has no GitLab, and reads
    the one of the first cluster. Gives what the server's configuration says of the cluster and of the placement."""
    def at(path, ref="main"):
        return stage.api.status("GET", f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote(path, safe='')}/raw?ref={ref}")[1]
    lists, projects, applications = "platform/a2p/applications.yaml", "platform/a2p/projects.yaml", ("a2p", "gitlab-runner", "a2p-placement-far")
    before, pipeline = {path: at(path) for path in (lists, projects)}, at(".gitlab-ci.yml", "pipelines")
    [line] = re.findall(r"^  parent\.a2p-placement-local-b: .*\n", before[lists], re.M)
    [project] = [part for part in before[projects].split("---\n") if "\n  name: a2p-local-b\n" in part]
    [jobs] = re.findall(r"^  - local: /templates/a2p-terraform\.yml\n(?:    .*\n)+", pipeline, re.M)
    charts, image = line.split()[3], re.search(r"image: (\S+)", jobs)[1]

    def as_far(text):
        return text.replace("local-b", "far")
    added = {lists: before[lists].replace(line, line + as_far(line)), projects: before[projects].rstrip("\n") + "\n---\n" + as_far(project).rstrip("\n") + "\n",
             "capacity/argocd/far/README.md": "The placement far.\n",  # without a file, Argo CD finds no directory
             **{f"platform/far/{name}.yaml": as_far(at(f"platform/apps/{name.replace('far', 'local-b')}.yaml")) for name in applications}}
    kind = os.environ | {"KIND_CLUSTER": FAR}
    run("scripts/kind.sh", "down", env=kind)
    try:
        run("scripts/kind.sh", "up", env=kind)
        others = re.compile(r"gitlab-ce|postgres|mysql|rabbitmq|kafka|crossplane|distribution|^a2p/a2p:|^a2p/terraform:")
        images = [i for i in run("scripts/platform.sh", "images").split() if not others.search(i)]
        run("scripts/kind.sh", "load", *images, image, env=kind)
        say(f"    the cluster {FAR} runs, and has {len(images) + 1} images")
        far("apply", "--server-side", "-k", "platform/argocd")
        far("-n", "argocd", "rollout", "status", "statefulset/argocd-application-controller", "deployment/argocd-repo-server", "--timeout=300s")
        node = run("docker", "inspect", f"{CONTEXT.removeprefix('kind-')}-control-plane", "--format", "{{.NetworkSettings.Networks.kind.IPAddress}}")
        port = get("service", "gitlab", "gitlab")["spec"]["ports"][0]["nodePort"]
        tokens = {}
        for role, access in ("plan", "not_protected"), ("apply", "ref_protected"):
            tokens[role] = stage.api("POST", "user/runners", {"runner_type": "project_type", "project_id": stage.project["id"], "tag_list": f"far-{role}", "run_untagged": False,
                                                              "locked": True, "description": f"far-{role}", "access_level": access})["token"]
        repository = get("secret", "a2p-repository", "argocd")
        objects = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": name}} for name in ("gitlab", "gitlab-runner")] + [
            # GitLab has the same name in both clusters, which is the name in every file.
            {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "gitlab", "namespace": "gitlab"}, "spec": {"ports": [{"name": "http", "port": 80, "targetPort": port}]}},
            {"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice", "metadata": {"name": "gitlab", "namespace": "gitlab", "labels": {"kubernetes.io/service-name": "gitlab"}},
             "addressType": "IPv4", "ports": [{"name": "http", "port": port}], "endpoints": [{"addresses": [node]}]},
            {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "runners", "namespace": "gitlab-runner"}, "stringData": tokens},
            {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "a2p-repository", "namespace": "argocd", "labels": repository["metadata"]["labels"]}, "data": repository["data"]}]
        far("apply", "--server-side", "-f", "-", input=json.dumps({"apiVersion": "v1", "kind": "List", "items": objects}))
        stage.commit("feat: add the placement far", added)
        stage.commit("ci: run the jobs of the placement far", {".gitlab-ci.yml": pipeline.replace(jobs, jobs + jobs.replace("placement: local\n", "placement: far\n").replace("[terraform-", "[far-"))}, "pipelines")
        far("apply", "-f", "-", input=Path("platform/root.yaml").read_text().replace("path: platform/apps", "path: platform/far"))
        for name in ("platform", *applications):
            until(f"{name} is synced and healthy there", lambda s: s == ("Synced", "Healthy"),
                  lambda: (lambda s: (s.get("sync", {}).get("status"), s.get("health", {}).get("status")))((far_has("application", name) or {}).get("status", {})), 420, 5)
        [cluster] = [c["cluster"] for c in json.loads(run("kubectl", "config", "view", "--raw", "-o", "json"))["clusters"] if c["name"] == f"kind-{FAR}"]
        files = {"ca_file": base64.b64decode(cluster["certificate-authority-data"]).decode(), "token_file": far("-n", "a2p", "create", "token", "server", "--duration=12h")}
        for name, content in files.items():
            (stage.dir / f"far-{name}").write_text(content)
        yield {"url": cluster["server"]} | {name: str(stage.dir / f"far-{name}") for name in files}, \
            {"name": "far", "provider": "kubernetes", "cluster": "far", "environment": "development", "argocd": {"project": "a2p-far", "repository": SOURCE, "revision": charts}}
    finally:
        subprocess.run(["docker", "unpause", f"{FAR}-control-plane"], capture_output=True)
        # Without its runner a job of far would wait without end.
        stage.commit("revert: no jobs of the placement far", {".gitlab-ci.yml": pipeline}, "pipelines")
        stage.commit("revert: take the placement far away", {path: before.get(path) for path in added})
        run("scripts/kind.sh", "down", env=kind)
        for runner in stage.api("GET", f"projects/{stage.project['id']}/runners?type=project_type"):
            if runner["description"].startswith("far-"):
                stage.api("DELETE", f"runners/{runner['id']}")


def clusters(stage):
    """Capacities in two clusters: each is made and observed in its own, one that is silent takes nothing from the other, and what is in one cannot be
    used from the other."""
    of, path = Redis(), "/capacities"
    service, attachment, there, here = "redis.e2e-r", "attachment.e2e-att", "namespace.e2e-there", "namespace.e2e-here"

    def wanted(identity, **parameters):
        kind, name = identity.split(".")
        return {"kind": kind, "name": name, "parameters": parameters}

    def ready(url="readyz"):
        status, text, _ = request("GET", f"{stage.url}/{url}", {}, context=stage.trust)
        return status, json.loads(text) if url == "readyz" else text

    def recorded():
        return sql("SELECT count(*) FROM request"), stage.writes()

    with cluster_far(stage) as (cluster, place):
        say("--- a placement in another cluster")
        stage.config |= {"clusters": {"far": cluster}, "placements": [place], "offerings": [
            {"kind": "namespace", "module": "terraform", "placements": ["local", "far"], "description": "A namespace", "settings": {"root_module": 1}},
            {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["far"], "description": "64 MiB, 256 MiB of storage", "settings": {"memory_mib": 64, "storage_mib": 256}},
            {"kind": "attachment", "module": "argocd", "placements": ["far"], "description": "For services of far", "settings": {}}]}
        stage.restart()
        check("/readyz names both clusters", {name: state for name, state in ready()[1].items() if name.startswith("kubernetes")} == {"kubernetes": "ok", "kubernetes/far": "ok"}, ready())
        kinds = {"namespace": {}, "redis": {"values": {"plan": ["tiny"]}}, "attachment": {}}
        stage.declares("alice", VERSIONS[1], placements=["far"], kinds=kinds)
        for identity, parameters in (there, {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}), (service, {"plan": "tiny"}):
            stage.owner.merge(stage.submit("alice", "POST", path, wanted(identity, **parameters)))
        stage.reaches(there, "ready", 420)
        stage.reaches(service, "ready", 420)
        stage.owner.merge(stage.submit("alice", "POST", path, wanted(attachment, service=service, namespace="e2e-there", alias="cache", rotation=1)))
        stage.reaches(attachment, "ready", 420)
        stage.declares("alice", VERSIONS[1], placements=["local", "far"], kinds=kinds)
        stage.owner.merge(stage.submit("alice", "POST", path, wanted(here, cpu_millicores=500, memory_mib=512, pods=5)))
        stage.reaches(here, "ready")

        say("--- each is in its cluster, and in no other")
        made = {"namespace": ("a2p-ns-e2e-there", "a2p-redis-e2e-r"), "application": ("a2p-redis-e2e-r", "a2p-att-e2e-att")}
        found = {name: (bool(far_has(kind, name)), bool(get(kind, name, "argocd"))) for kind, names in made.items() for name in names}
        check(f"{len(found)} objects are there and not here", set(found.values()) == {(True, False)}, found)
        check("and the namespace from here is not there", get("namespace", "a2p-ns-e2e-here") and not far_has("namespace", "a2p-ns-e2e-here"))
        data = {key: base64.b64decode(value).decode() for key, value in far_has("secret", "a2p-att-cache", "a2p-ns-e2e-there")["data"].items()}
        said = far("exec", "-i", "-n", "a2p-redis-e2e-r", "redis-0", "--", "sh", "-c", of.LOGIN, "sh", data["host"], data["username"], "PING", input=data["password"] + "\n")
        check("the Secret opens the redis", said == "PONG", said)

        say("--- a namespace of one cluster cannot use a service of the other")
        before = recorded()
        status, answer, text = stage.call("alice", "POST", path, wanted("attachment.e2e-across", service=service, namespace="e2e-here", alias="cache", rotation=1))
        message = answer["messages"][0]
        check("it is refused at the namespace", (message["code"], message["path"]) == ("invalid_parameters", "$.parameters.namespace") and "another cluster" in message["content"], text)
        check("no answer names a cluster or a place", not re.search(r"\bfar\b|local", text), text)
        check("nothing was recorded or written", recorded() == before, (before, recorded()))

        say("--- one cluster is silent")
        run("docker", "pause", f"{FAR}-control-plane")
        begun, late = time.monotonic(), 0
        for identity in service, there, attachment:
            stage.reaches(identity, "unknown (kubernetes_unavailable)", 240)
        check("/readyz says which one", ready() == (503, ready()[1]) and ready()[1]["kubernetes"] == "ok" and ready()[1]["kubernetes/far"] != "ok", ready())
        check("the server still serves", ready("servez")[0] == 200, ready("servez"))
        before = recorded()
        found = stage.outcome("alice", "POST", path, wanted("redis.e2e-new", plan="tiny"))
        check("nothing new can be asked for there", found == "upstream_unavailable" and recorded() == before, (found, before, recorded()))
        while time.monotonic() - begun < 300:
            c = stage.capacity(here)
            late = max(late, (datetime.now(timezone.utc) - datetime.fromisoformat(c["observed_at"])).total_seconds())
            assert c["phase"] == "ready", c
            time.sleep(5)
        check(f"the namespace of the other one was ready for 5 minutes, and observed {late:.0f} s ago at most", late < 120)
        run("docker", "unpause", f"{FAR}-control-plane")
        for identity in service, there, attachment:
            stage.reaches(identity, "ready")
        until("/readyz is well again", lambda s: s == 200, lambda: ready()[0], 60)

        say("--- the name of a placement stays in its cluster")
        moved = stage.dir / "moved.json"
        moved.write_text(json.dumps(stage.config | {"placements": [{k: v for k, v in place.items() if k != "cluster"}]}))
        done = subprocess.run([stage.binary, "serve", "--config", str(moved)], text=True, capture_output=True, timeout=60, env=os.environ | {"SSL_CERT_FILE": str(stage.dir / "tls.crt")})
        check("a server that has it in another one does not start", done.returncode != 0 and "far stands for" in done.stderr, done.stderr[-500:])

        released(stage, ("alice", attachment))
        released(stage, ("alice", service), ("alice", there), ("alice", here))
        gone = {name: far_has(kind, name) for kind, names in made.items() for name in names}
        check("nothing is left there", not any(gone.values()), gone)


SCENARIOS = {"terraform": terraform, "crossplane": crossplane, "argocd": argocd, "gitops": gitops, "agents": agents, "recovery": recovery, "observe": observe,
             "attribution": attribution, "redis": redis, "postgresql": postgresql, "mysql": mysql, "rabbitmq": rabbitmq, "kafka": kafka, "catalog": catalog, "backstage": backstage, "placements": placements,
             "operation": operation, "crossplane-aws-offline": lambda stage: crossplane_offline(stage, AWS),
             "crossplane-gcp-offline": lambda stage: crossplane_offline(stage, GOOGLE), "clusters": clusters, "upgrade": upgrade}


def main():
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))  # so that the first project is put back
    if sys.argv[1:] == ["rebuild"]:
        rebuild()
        api = administrator()
    else:
        with Stage() as stage:
            say("--- discovery")
            discovery(stage)
            for name in sys.argv[1:]:
                say(f"=== {name}")
                SCENARIOS[name](stage)
            say("--- log")
            no_secret_in_the_log(stage)
            no_secret_in_the_database(stage)
            check("the server stops with 0", stage.stop() == 0)
        api = stage.api
    if found := existing(api):
        raise SystemExit(f"e2e: something is left: {found}")
    if FAILED:
        raise SystemExit(f"e2e: {len(FAILED)} checks failed: {'; '.join(FAILED)}")
    say("e2e: ok, nothing is left")


if __name__ == "__main__":
    main()
