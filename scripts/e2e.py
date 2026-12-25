"""The scenarios of scripts/e2e.sh, which starts this file. Standard library only."""

import base64
import contextlib
import hashlib
import http.server
import json
import os
import re
import secrets
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from pathlib import Path

CONTEXT = "kind-" + os.environ.get("KIND_CLUSTER", "a2p")
PROJECT, ASIDE = "a2p", "a2p-before-e2e"
DIRECTORIES = ("terraform/platform/capacity", "platform/a2p-groups", "platform/a2p-caches")
GROUPS = "groups.groups.gitlab.m.crossplane.io"
SOURCE = "http://gitlab.gitlab.svc/root/a2p.git"
OWNER = "a2p.chussenot.github.io/owner"
# Argo CD can begin to repair a cache while it removes it. The cluster refuses, and it gives up after 5 minutes and some seconds.
RELEASED = 420
APPLY = "apply terraform/platform"
START = time.monotonic()


def say(text):
    minutes, seconds = divmod(int(time.monotonic() - START), 60)
    print(f"{minutes:02}:{seconds:02}  {text}", flush=True)


def check(what, condition, found=""):
    if not condition:
        raise AssertionError(f"{what}: {found}")
    say(f"ok  {what}")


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
            raise AssertionError(f"{what}: not after {limit} s, saw {seen}")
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

    def __init__(self, target):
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

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Pass)
        self.url = f"http://127.0.0.1:{self.server.server_port}"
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
        """As the owner merges: once the plan has passed, after a rebase when main has moved."""
        path = f"{self.path}/merge_requests/{number}"

        def state():
            return self.api("GET", path)["detailed_merge_status"]

        # Just after another merge GitLab can still say "mergeable" of a branch that is behind, and then refuse: look again.
        for _ in range(5):
            until(f"merge request {number} can be merged", lambda s: s in ("mergeable", "need_rebase"), state)
            if state() == "need_rebase":
                self.api("PUT", f"{path}/rebase")
                until(f"merge request {number} is rebased", lambda m: not m["rebase_in_progress"] and m["detailed_merge_status"] == "mergeable",
                      lambda: self.api("GET", f"{path}?include_rebase_in_progress=true"))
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

    def apply_again(self):
        """Runs the last apply job of main again, or a new pipeline when it had succeeded."""
        pipeline = self.api("GET", f"{self.path}/pipelines?ref=main&per_page=1")[0]
        job = next(j for j in self.api("GET", f"{self.path}/pipelines/{pipeline['id']}/jobs") if j["name"] == APPLY)
        if job["status"] == "success":
            self.api("POST", f"{self.path}/pipeline", {"ref": "main"})
        else:
            self.api("POST", f"{self.path}/jobs/{job['id']}/retry")
        say("    the owner ran the apply again")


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


def existing(api):
    """Every Capacity there is: on GitLab's main, in the commit under test and in the cluster."""
    found = []
    for directory in DIRECTORIES:
        status, text, _ = api.status("GET", f"projects/root%2F{PROJECT}/repository/tree?ref=main&per_page=100&path={directory}")
        if status == 200:
            found += [f"GitLab: {f['path']}" for f in json.loads(text) if f["name"].endswith(".json")]
    found += [f"HEAD: {f}" for f in run("git", "ls-tree", "--name-only", "HEAD", *(d + "/" for d in DIRECTORIES)).splitlines() if f.endswith(".json")]
    kinds = f"namespaces,applications.argoproj.io,{GROUPS}"
    for name in kubectl("get", kinds, "-A", "-o", "name").splitlines():
        if re.search(r"/a2p-(ns|cache|group)-", name):
            found.append(f"the cluster: {name}")
    return found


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
        self.renamed = False
        self.keys, self.kills = [], 0  # kills: those that a call was waiting for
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
        self.configure()
        self.start()

    def configure(self):
        run("scripts/a2p.sh", "setup", env=os.environ | {"A2P_SERVE_DIR": str(self.dir), "A2P_DATABASE": "e2e"})
        self.config = json.loads((self.dir / "config.json").read_text())
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(self.dir / "tls.crt", self.dir / "tls.key")
        profile = json.dumps({"ucp": {
            "version": "2026-08-25", "services": {}, "payment_handlers": {},
            "capabilities": {"io.github.chussenot.platform.capacity": [{
                "version": "2026-12-24",
                "spec": "https://chussenot.github.io/a2p/reference/capacity-api/",
                "schema": "https://chussenot.github.io/a2p/ucp/2026-12-24/capacity.json"}]}}}).encode()

        class Profile(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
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
        with socket.socket() as free:
            free.bind(("127.0.0.1", 0))
            port = free.getsockname()[1]
        self.url = f"https://127.0.0.1:{port}"
        self.trust = ssl.create_default_context(cafile=str(self.dir / "tls.crt"))
        self.config |= {"listen": f"127.0.0.1:{port}", "public_url": self.url}
        (self.dir / "config.json").write_text(json.dumps(self.config))
        # `setup` made alice. A token that was replaced stays in `former`, to be looked for.
        self.tokens, self.former = {"alice": (self.dir / "alice.token").read_text().strip()}, []
        self.a2p("update", "alice", "--profile", self.profile("alice"), "--policy", self.policy())
        self.tokens["bob"] = self.a2p("create", "--name", "bob", "--owner", "e2e", "--profile", self.profile("bob"), "--policy", self.policy())

    def policy(self, **changes):
        """A file with a policy: every kind, within limits, unless told otherwise."""
        path = self.dir / f"policy-{secrets.token_hex(4)}.json"
        path.write_text(json.dumps({"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}, "gitlab-group": {}, "cache": {}}} | changes))
        return str(path)

    def a2p(self, *arguments, database="admin.url", code=0, command="agent"):
        """An act of the administrator. Returns the output, or the error when it must fail."""
        done = subprocess.run(["dist/a2p", command, *arguments, "--database", str(self.database / database)], text=True, capture_output=True)
        if done.returncode != code:
            raise AssertionError(f"a2p {command} {" ".join(arguments)}: exit {done.returncode}: {done.stderr}")
        return (done.stderr if code else done.stdout).strip()

    def profile(self, agent):
        return f"https://127.0.0.1:{self.profiles.server_port}/{agent}.json"

    def start(self, status=200):
        """Until /readyz has this status: 503 when one of the systems is away."""
        with self.log.open("a") as log:
            self.server = subprocess.Popen(
                ["dist/a2p", "serve", "--config", str(self.dir / "config.json")], stderr=log,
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
        with socket.socket() as free:
            free.bind(("127.0.0.1", 0))
            port = free.getsockname()[1]
        (self.dir / "second.json").write_text(json.dumps(self.config | {"listen": f"127.0.0.1:{port}"}))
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
        status, text, _ = request(method, f"{url or self.url}/v1{path}", headers, json.dumps(body).encode() if body is not None else None, self.trust)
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

    def reaches(self, identity, phase, limit=None):
        """Follows a Capacity to a phase that was observed since. Returns the phases before it."""
        limit = limit or (RELEASED if phase == "released" else 300)
        asked = datetime.now(timezone.utc)

        def seen_now():
            c = self.capacity(identity)
            old = c["phase"] != "released" and datetime.fromisoformat(c["observed_at"]) < asked
            return f"{c['phase']} ({c['reason']})" + (", as of before" if old else "")
        seen = until(f"{identity} is {phase}", lambda p: p == phase or p.split(" ")[0] == phase and "before" not in p, seen_now, limit)
        say(f"ok  {identity}: {' -> '.join(seen)}")
        return seen[:-1]

    def writes(self):
        """How many branches and merge requests GitLab has."""
        path = f"projects/{self.project['id']}"
        return (len(self.api("GET", f"{path}/repository/branches?per_page=100&search=a2p/")),
                len(self.api("GET", f"{path}/merge_requests?state=all&per_page=100")))

    def main(self):
        """The commit GitLab's main is at."""
        return self.api("GET", f"projects/{self.project['id']}/repository/branches/main")["commit"]["id"]

    def followed(self):
        """Until Argo CD has compared the cluster with GitLab's main."""
        until("Argo CD reads GitLab's main", lambda seen: seen == {self.main()}, lambda: {argo(name)[0] for name in ("a2p-caches", "a2p-groups")}, 120)

    def retire(self, project):
        """The project of the run ends: nobody has a token for it, and its name is free."""
        for account in self.api("GET", f"projects/{project}/service_accounts"):
            for token in self.api("GET", f"personal_access_tokens?state=active&user_id={account['id']}"):
                self.api("DELETE", f"personal_access_tokens/{token['id']}")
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
        run("scripts/gitlab.sh", "argocd")
        self.followed()
        # What the run left there goes with its files.
        until("Argo CD has removed what the run requested", lambda left: not left, lambda: [
            n for n in kubectl("get", f"applications.argoproj.io,{GROUPS}", "-A", "-o", "name").splitlines()
            if re.search(r"/a2p-(cache|group)-", n)], 180)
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
        ("commit to main", "POST", "repository/commits", {"branch": "main", "commit_message": "x", "actions": [
            {"action": "create", "file_path": "x", "content": "x"}]}),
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


def terraform(stage):
    def body(name, cpu=500, memory=512, pods=5):
        return {"kind": "namespace", "name": name, "parameters": {"cpu_millicores": cpu, "memory_mib": memory, "pods": pods}}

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
    changed = stage.api("GET", f"projects/{stage.project['id']}/merge_requests/{number}/diffs")
    check("it adds one file", [(d["new_path"], d["new_file"]) for d in changed] == [("terraform/platform/capacity/e2e-a.json", True)], changed)
    check("the phase is requested, and nothing is provisioned", stage.phase(a).startswith("requested") and get("namespace", "a2p-ns-e2e-a") is None)
    check("the server stops with 0", stage.stop() == 0)
    stage.start()
    status, _, again = stage.call("alice", "POST", "/capacities", body("e2e-a"), key)
    check("the same request after a restart gets the same receipt", (status, again) == (202, first), again)
    check("the same key for another request is refused", stage.outcome("alice", "POST", "/capacities", body("e2e-a", pods=6), key) == "idempotency_key_reused")
    check("a second request for it is refused", stage.outcome("alice", "POST", "/capacities", body("e2e-a")) == "change_in_progress")
    check("another agent does not see it", stage.outcome("bob", "GET", f"/capacities/{a}") == "not_found")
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
    until("the open request is behind main", lambda m: m == "needs_rebase", lambda: stage.capacity(b)["change"]["mergeability"], 120)
    # The namespace is made, its quota is not.
    with refusing("/resourcequotas", "CREATE", "object.metadata.namespace == 'a2p-ns-e2e-b'"):
        stage.owner.merge(failing)
        stage.reaches(b, "failed (partially_applied)")
        states = {r["kind"]: r["state"] for r in stage.capacity(b)["resources"]}
        check(f"each resource has its own state: {states}", states["Namespace"] == "matching" and states["ResourceQuota"] == "absent")
        check("the Capacity of the other request is still ready", stage.phase(a).startswith("ready"))
    stage.owner.wait_for_main()
    stage.owner.apply_again()
    stage.reaches(b, "ready")

    say("--- drift")
    kubectl("patch", "resourcequota", "capacity", "-n", "a2p-ns-e2e-a", "--type=merge", "--patch", '{"spec":{"hard":{"pods":"40"}}}')
    stage.reaches(a, "drifted (differs_from_main)", 90)
    stage.owner.apply_again()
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
    """GitLab's number for each group and runner that Crossplane has."""
    kinds = "groups.groups.gitlab.m.crossplane.io,runners.instance.gitlab.m.crossplane.io"
    objects = json.loads(kubectl("get", kinds, "-A", "-o", "json"))["items"]
    return {f"{o['kind']} {o['metadata']['name']}": o["metadata"]["annotations"].get("crossplane.io/external-name") for o in objects}


def made_by_crossplane(api):
    runners = [api("GET", f"runners/{runner['id']}") for runner in api("GET", "runners/all")]
    return sorted(run("scripts/gitlab.sh", "groups").splitlines()), sorted((r["description"], r["access_level"], r["tag_list"]) for r in runners)


def rebuild():
    """The cluster is deleted and made again from the commit; then the ways to lose GitLab's volume."""
    paths = {"cache.e2e-x": "platform/a2p-caches/e2e-x.json", "namespace.e2e-x": "terraform/platform/capacity/e2e-x.json"}
    state = Path(os.environ.get("XDG_STATE_HOME", Path.home() / ".local/state")) / "a2p"
    file = f"projects/root%2F{PROJECT}/repository/files/{{}}"
    main_branch = f"projects/root%2F{PROJECT}/repository/branches/main"

    def files(api, method, text, contents):
        for path, content in contents.items():
            api(method, file.format(urllib.parse.quote(path, safe="")), {"branch": "main", "commit_message": text} | ({"content": content} if content else {}))

    def requested():
        """What was requested: the same objects as before, or not. None while one is not there or not at work."""
        quota, cache_ = get("resourcequota", "capacity", "a2p-ns-e2e-x"), get("deployment", "cache", "a2p-cache-e2e-x")
        if not quota or not cache_ or cache_["status"].get("readyReplicas") != 1:
            return None
        return [quota["metadata"]["uid"], get("namespace", "a2p-ns-e2e-x")["metadata"]["uid"], *living("e2e-x")]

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
        for identity, body in (("cache.e2e-x", cache("e2e-x")), ("namespace.e2e-x", {
                "kind": "namespace", "name": "e2e-x", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}})):
            stage.owner.merge(stage.submit("alice", "POST", "/capacities", body))
            stage.reaches(identity, "ready")
            path = paths[identity]
            contents[path] = stage.api.status("GET", f"projects/{stage.project['id']}/repository/files/{urllib.parse.quote(path, safe='')}/raw?ref=main")[1]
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
    made, former = made_by_crossplane(api), numbers()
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
    now = made_by_crossplane(api)
    check("Crossplane made the same groups and runners again, each with its own place and rights", all(made) and now == made, f"{made}, then {now}")
    check("although this GitLab gives them other numbers", numbers() != former, former)
    until("both runners take jobs again", lambda s: s == ["online", "online"], lambda: [r["status"] for r in api("GET", "runners/all")], 300)
    project = api("GET", f"projects/root%2F{PROJECT}")["id"]
    check("main is applied", Owner(api, project).wait_for_main(pushed=True) == "success")
    check("nothing requested was removed or restarted", requested() == before)

    say("--- down with what was requested, then up from the backup it made")
    code, said = platform_script("down")
    check("down ends with 0", code == 0, said[-1500:])
    check("what was requested is gone", all(get("namespace", name) is None for name in ("a2p-ns-e2e-x", "a2p-cache-e2e-x")))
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


def no_secret_in_the_database(stage):
    """Whatever the scenarios did: only digests."""
    dump = kubectl("exec", "a2p-database-0", "-n", "a2p-database", "--", "pg_dump", "--username=postgres", "--inserts", "e2e")
    looked = [*stage.tokens.values(), *stage.former, *stage.keys, *((stage.dir / f).read_text().strip() for f in ("gitlab-token", "kubernetes-token"))]
    check(f"none of {len(looked)} tokens and keys is in the database", "INSERT INTO public.event" in dump and not [s for s in looked if s in dump or s.encode().hex() in dump])


SCENARIOS = {"terraform": terraform, "crossplane": crossplane, "argocd": argocd, "gitops": gitops, "agents": agents, "recovery": recovery, "observe": observe,
             "attribution": attribution}


def main():
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))  # so that the first project is put back
    if sys.argv[1:] == ["rebuild"]:
        rebuild()
        if found := existing(administrator()):
            raise SystemExit(f"e2e: something is left: {found}")
        say("e2e: ok, nothing is left")
        return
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
    if found := existing(stage.api):
        raise SystemExit(f"e2e: something is left: {found}")
    say("e2e: ok, nothing is left")


if __name__ == "__main__":
    main()
