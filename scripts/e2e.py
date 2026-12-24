"""The scenarios of scripts/e2e.sh, which starts this file. Standard library only."""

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
from datetime import datetime, timezone
from pathlib import Path

CONTEXT = "kind-" + os.environ.get("KIND_CLUSTER", "a2p")
PROJECT, ASIDE = "a2p", "a2p-before-e2e"
DIRECTORIES = ("terraform/platform/capacity", "platform/a2p-groups", "platform/a2p-caches")
OWNER = "a2p.chussenot.github.io/owner"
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


class Owner:
    """What a person does in GitLab: read, merge, close, run again."""

    def __init__(self, api, project):
        self.api, self.path = api, f"projects/{project}"

    def merge(self, number):
        """As the owner merges: once the plan has passed, after a rebase when main has moved."""
        path = f"{self.path}/merge_requests/{number}"

        def state():
            return self.api("GET", path)["detailed_merge_status"]

        until(f"merge request {number} can be merged", lambda s: s in ("mergeable", "need_rebase"), state)
        if state() == "need_rebase":
            self.api("PUT", f"{path}/rebase")
            until(f"merge request {number} is rebased", lambda m: not m["rebase_in_progress"] and m["detailed_merge_status"] == "mergeable",
                  lambda: self.api("GET", f"{path}?include_rebase_in_progress=true"))
        self.api("PUT", f"{path}/merge")
        say(f"    the owner merged merge request {number}")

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


def existing(api):
    """Every Capacity there is: on GitLab's main, in the served checkout and in the cluster."""
    found = []
    for directory in DIRECTORIES:
        status, text, _ = api.status("GET", f"projects/root%2F{PROJECT}/repository/tree?ref=main&per_page=100&path={directory}")
        if status == 200:
            found += [f"GitLab: {f['path']}" for f in json.loads(text) if f["name"].endswith(".json")]
    main = Path(run("git", "rev-parse", "--path-format=absolute", "--git-common-dir")).parent
    for checkout in {main, Path.cwd()}:
        found += [f"{checkout}: {f}" for f in run("git", "-C", str(checkout), "ls-tree", "--name-only", "HEAD", *(d + "/" for d in DIRECTORIES)).splitlines()
                  if f.endswith(".json")]
    kinds = "namespaces,applications.argoproj.io,groups.groups.gitlab.m.crossplane.io"
    for name in kubectl("get", kinds, "-A", "-o", "name").splitlines():
        if re.search(r"/a2p-(ns|cache|group)-", name):
            found.append(f"the cluster: {name}")
    return found


def rename(api, old, new):
    api("PUT", f"projects/root%2F{old}", {"path": new, "name": new})


class Stage:
    """The project of the run, the server, its agents, and the way back."""

    def __init__(self):
        run("scripts/gitlab.sh", "token")
        url = run("scripts/gitlab.sh", "url")
        store = Path(os.environ.get("XDG_CONFIG_HOME", Path.home() / ".config")) / "a2p"
        self.api = GitLab(url, (store / "gitlab-token").read_text().strip())
        self.dir = Path(tempfile.mkdtemp(prefix="a2p-e2e-"))
        self.log = self.dir / "server.log"
        self.server = self.profiles = None
        self.renamed = False
        self.keys = []

    def __enter__(self):
        if self.api.status("GET", f"projects/root%2F{ASIDE}")[0] == 200:
            say("a run was interrupted: putting the first project back")
            self.renamed = True
            self.put_back()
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
        check("main of the new project is applied", self.owner.wait_for_main(pushed=True) == "success")
        self.configure()
        self.start()

    def configure(self):
        run("scripts/a2p.sh", "setup", env=os.environ | {"A2P_SERVE_DIR": str(self.dir)})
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
        self.tokens = {name: secrets.token_hex(32) for name in ("alice", "bob")}
        every = {"namespace": {"max": {"cpu_millicores": 1000}}}
        self.config |= {"listen": f"127.0.0.1:{port}", "public_url": self.url, "agents": [
            {"name": name, "token_sha256": hashlib.sha256(token.encode()).hexdigest(), "profile": self.profile(name), "kinds": every}
            for name, token in self.tokens.items()]}
        (self.dir / "config.json").write_text(json.dumps(self.config))

    def profile(self, agent):
        return f"https://127.0.0.1:{self.profiles.server_port}/{agent}.json"

    def start(self):
        with self.log.open("a") as log:
            self.server = subprocess.Popen(
                ["dist/a2p", "serve", "--config", str(self.dir / "config.json")], stderr=log,
                env=os.environ | {"SSL_CERT_FILE": str(self.dir / "tls.crt")})

        def ready():
            try:
                return request("GET", f"{self.url}/readyz", {}, context=self.trust)[0]
            except OSError:
                return self.server.poll()
        until("the server is ready", lambda status: status == 200, ready, 30, 0.2)

    def stop(self):
        self.server.send_signal(signal.SIGTERM)
        code, self.server = self.server.wait(60), None
        return code

    def call(self, agent, method, path, body=None, key=None):
        """An operation. Returns its status, its answer and the raw text."""
        headers = {"Authorization": f"Bearer {self.tokens[agent]}", "UCP-Agent": f'profile="{self.profile(agent)}"'}
        if body is not None:
            headers["Content-Type"] = "application/json"
        if method != "GET":
            headers["Idempotency-Key"] = key or secrets.token_hex(16)
            self.keys.append(headers["Idempotency-Key"])
        status, text, _ = request(method, f"{self.url}/v1{path}", headers, json.dumps(body).encode() if body is not None else None, self.trust)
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

    def reaches(self, identity, phase, limit=300):
        """Follows a Capacity to a phase. Returns the phases before it."""
        seen = until(f"{identity} is {phase}", lambda p: p == phase or p.split(" ")[0] == phase, lambda: self.phase(identity), limit)
        say(f"ok  {identity}: {' -> '.join(seen)}")
        return seen[:-1]

    def writes(self):
        """How many branches and merge requests GitLab has."""
        path = f"projects/{self.project['id']}"
        return (len(self.api("GET", f"{path}/repository/branches?per_page=100&search=a2p/")),
                len(self.api("GET", f"{path}/merge_requests?state=all&per_page=100")))

    def put_back(self):
        """The first project is root/a2p again, and its main is what is provisioned."""
        if self.api.status("GET", f"projects/root%2F{PROJECT}")[0] == 200:
            project = self.api("GET", f"projects/root%2F{PROJECT}")
            Owner(self.api, project["id"]).wait_for_main()
            name = f"a2p-e2e-{datetime.now(timezone.utc):%Y%m%d-%H%M%S}"
            rename(self.api, PROJECT, name)
            for account in self.api("GET", f"projects/{project['id']}/service_accounts"):
                for token in self.api("GET", f"personal_access_tokens?state=active&user_id={account['id']}"):
                    self.api("DELETE", f"personal_access_tokens/{token['id']}")
            say(f"the project of the run is root/{name}, its tokens are revoked")
        rename(self.api, ASIDE, PROJECT)
        first = self.api("GET", f"projects/root%2F{PROJECT}")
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
    ]:
        kind = "application/merge-patch+json" if method == "PATCH" else "application/json"
        status = request(method, stage.config["kubernetes"]["url"] + path, {"Authorization": f"Bearer {token}", "Content-Type": kind},
                         json.dumps(body).encode() if body else None, trust)[0]
        check(f"Kubernetes refuses the server: {what}, {status}", status == 403, status)


def no_secret_in_the_log(stage):
    log = stage.log.read_text()
    found = [s for s in [*stage.tokens.values(), *stage.keys, *((stage.dir / f).read_text().strip() for f in ("gitlab-token", "kubernetes-token"))] if s in log]
    lines = [json.loads(line) for line in log.splitlines()]
    writes = [line for line in lines if line["msg"] == "write"]
    check(f"the log has {len(lines)} lines, {len(writes)} of them the audit trail, and no token or key", not found and len(writes) == len(stage.keys), (len(writes), len(stage.keys)))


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
    until("one branch and one merge request", lambda w: w == one, stage.writes, 30)  # GitLab lists a branch a little late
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
    check("the namespace names its owner", get("namespace", "a2p-ns-e2e-a")["metadata"]["annotations"][OWNER] == "alice")

    say("--- change, and two requests that an owner decides otherwise")
    change = stage.submit("alice", "PUT", f"/capacities/{a}", {"parameters": {"cpu_millicores": 1000, "memory_mib": 1024, "pods": 6}})
    rejected = stage.submit("alice", "POST", "/capacities", body("e2e-c"))
    failing = stage.submit("alice", "POST", "/capacities", body("e2e-b"))
    check("an open change leaves the Capacity as it is", stage.phase(a).startswith("ready") and stage.capacity(a)["parameters"]["pods"] == 5)
    stage.owner.close(rejected)
    check("a request that the owner closes is rejected", stage.phase(c).startswith("rejected"))
    stage.owner.merge(change)
    stage.reaches(a, "ready")
    quota = get("resourcequota", "capacity", "a2p-ns-e2e-a")["spec"]["hard"]
    check(f"the quota on the cluster is {quota}", quota == {"requests.cpu": "1", "requests.memory": "1Gi", "limits.memory": "1Gi", "pods": "6"})

    say("--- failure half way, and its recovery")
    until("the open request is behind main", lambda m: m == "needs_rebase", lambda: stage.capacity(b)["change"]["mergeability"], 60)
    # A rule of the cluster that refuses the quota: the namespace is made, the quota is not.
    refusal = {"apiVersion": "v1", "kind": "List", "items": [
        {"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicy", "metadata": {"name": "a2p-e2e"},
         "spec": {"failurePolicy": "Fail", "matchConstraints": {"resourceRules": [
             {"apiGroups": [""], "apiVersions": ["v1"], "operations": ["CREATE"], "resources": ["resourcequotas"]}]},
             "validations": [{"expression": "object.metadata.namespace != 'a2p-ns-e2e-b' && object.metadata.name != 'a2p-e2e-probe'", "message": "refused by the end-to-end test"}]}},
        {"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicyBinding", "metadata": {"name": "a2p-e2e"},
         "spec": {"policyName": "a2p-e2e", "validationActions": ["Deny"]}}]}
    try:
        kubectl("apply", "-f", "-", input=json.dumps(refusal))
        until("the cluster refuses the quota", bool, lambda: subprocess.run(
            ["kubectl", "--context", CONTEXT, "create", "quota", "a2p-e2e-probe", "--dry-run=server"],
            capture_output=True, text=True).stderr.count("refused by the end-to-end test"), 60)
        stage.owner.merge(failing)
        stage.reaches(b, "failed (partially_applied)")
        states = {r["kind"]: r["state"] for r in stage.capacity(b)["resources"]}
        check(f"each resource has its own state: {states}", states["Namespace"] == "matching" and states["ResourceQuota"] == "absent")
        check("the Capacity of the other request is still ready", stage.phase(a).startswith("ready"))
    finally:
        kubectl("delete", "validatingadmissionpolicybinding,validatingadmissionpolicy", "a2p-e2e", "--ignore-not-found")
    stage.owner.wait_for_main()
    stage.owner.apply_again()
    stage.reaches(b, "ready")

    say("--- drift")
    kubectl("patch", "resourcequota", "capacity", "-n", "a2p-ns-e2e-a", "--type=merge", "--patch", '{"spec":{"hard":{"pods":"40"}}}')
    check("a quota changed by hand is reported as drifted", stage.phase(a) == "drifted (differs_from_main)", stage.phase(a))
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
    check("the name is free for another agent, and the first one does not see it any more",
          stage.outcome("alice", "GET", f"/capacities/{a}") == "not_found")
    stage.owner.close(last)


SCENARIOS = {"terraform": terraform}


def main():
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))  # so that the first project is put back
    with Stage() as stage:
        say("--- discovery")
        discovery(stage)
        for name in sys.argv[1:]:
            say(f"=== {name}")
            SCENARIOS[name](stage)
        say("--- log")
        no_secret_in_the_log(stage)
        check("the server stops with 0", stage.stop() == 0)
    if found := existing(stage.api):
        raise SystemExit(f"e2e: something is left: {found}")
    say("e2e: ok, nothing is left")


if __name__ == "__main__":
    main()
