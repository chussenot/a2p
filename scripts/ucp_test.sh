#!/usr/bin/env bash
# Checks what the server says against the published schemas: the real answers that the
# tests named TestSamples of any package write into $A2P_SAMPLES, one file each, named
# <schema>__<name>.json. <schema> is a $def of docs/ucp/2026-12-24/capacity.json, or
# `profile` or `ucp-error`, which are UCP's own schemas. Also checks those files
# themselves, the authority of the addresses in the profile, and that a broken sample is
# refused. No schema is fetched: every $ref is resolved from the files of the repository.
set -euo pipefail
cd "$(dirname "$0")/.."

# There must be a sample of each. Add a $def here with the first answer that has it.
samples=(profile ucp-error ucp_success ucp_error outcome error
  create_request change_request release_request kinds_answer capacities_answer capacity_answer receipt_answer history_answer)

# mise sets the pins in a task; a direct call reads them from mise.toml.
pin() { grep -oE -m1 "\"$1(\[[a-z-]+\])?==[0-9.]+\"" mise.toml | tr -d '"'; }
JSONSCHEMA="${JSONSCHEMA:-$(pin jsonschema)}"
OPENAPI_SPEC_VALIDATOR="${OPENAPI_SPEC_VALIDATOR:-$(pin openapi-spec-validator)}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/samples"
A2P_SAMPLES="$tmp/samples" scripts/with-postgres.sh go test -count=1 -run '^TestSamples$' ./...

cat >"$tmp/check.py" <<'PY'
import copy, ipaddress, json, sys
from pathlib import Path
from urllib.parse import urlsplit

from jsonschema import Draft202012Validator
from openapi_spec_validator import validate as validate_openapi
from referencing import Registry
from referencing.jsonschema import DRAFT202012

OFFICIAL = Path("internal/ucp/testdata/ucp-v2026-08-25")
OURS = Path("docs/ucp/2026-12-24")
UCP = "https://ucp.dev/schemas/"
BASE = "https://chussenot.github.io/a2p/ucp/2026-12-24/"


def load(path):
    return json.loads(path.read_text())


schemas = {s["$id"]: s for s in map(load, OFFICIAL.rglob("*.json"))}
schemas[BASE + "capacity.json"] = capacity = load(OURS / "capacity.json")
documents = schemas | {BASE + "rest.openapi.json": load(OURS / "rest.openapi.json")}
# A registry without `retrieve`: a $ref to anything else is an error, not a request.
registry = Registry().with_resources((uri, DRAFT202012.create_resource(d)) for uri, d in documents.items())


def errors(document, ref):
    validator = Draft202012Validator(
        {"$ref": ref}, registry=registry, format_checker=Draft202012Validator.FORMAT_CHECKER)
    return [f"{e.json_path}: {e.message}" for e in validator.iter_errors(document)]


def refs(node):
    if isinstance(node, dict):
        if isinstance(node.get("$ref"), str):
            yield node["$ref"]
        node = list(node.values())
    if isinstance(node, list):
        for child in node:
            yield from refs(child)


def bound(name, url):
    """UCP's derivation algorithm (overview, "Authority Binding")."""
    parts = urlsplit(url)
    labels = (parts.hostname or "").rstrip(".").split(".")
    try:
        ipaddress.ip_address(parts.hostname or "")
        return False
    except ValueError:
        pass
    if parts.scheme != "https" or "@" in parts.netloc or len(labels) < 2:
        return False
    prefix = ".".join(reversed(labels))
    return name == prefix or name.startswith(prefix + ".")


def check_files():
    for uri, schema in schemas.items():
        Draft202012Validator.check_schema(schema)
    for uri, document in documents.items():
        for ref in refs(document):
            registry.resolver(uri).lookup(ref)
    for name, definition in capacity["$defs"].items():
        for example in definition.get("examples", []):
            if found := errors(example, f"{BASE}capacity.json#/$defs/{name}"):
                yield f"capacity.json: the example of {name}: {found}"
    openapi = OURS / "rest.openapi.json"
    validate_openapi(load(openapi), base_uri=openapi.resolve().as_uri())

    # The examples of the specification, so that a check that accepts anything fails.
    for name, url, want in [
        ("dev.ucp.shopping.checkout", "https://ucp.dev/x.json", True),
        ("dev.ucp.shopping.checkout", "https://shopping.ucp.dev/x.json", True),
        ("com.example.pay", "https://pay.example.com/x.json", True),
        ("dev.ucp.shopping.checkout", "https://ucp.dev@evil.example/x.json", False),
        ("com.examplecorp.pay", "https://example.com/x.json", False),
        ("com.example.pay", "https://cdn.example.com/x.json", False),
        ("com.example.pay", "http://example.com/x.json", False),
        ("com.example.pay", "https://localhost/x.json", False),
    ]:
        if bound(name, url) != want:
            yield f"the authority of {name} for {url} is not {want}"


def check_sample(name, document):
    schema = name.split("__")[0]
    if schema == "profile":
        yield from errors(document, UCP + "profile.json#/$defs/business_schema")
        for registry_name in "services", "capabilities":
            for name, entries in document.get("ucp", {}).get(registry_name, {}).items():
                for entry in entries:
                    if not bound(name, entry["schema"]):
                        yield f"{name} is not bound to {entry['schema']}"
                    if entry["schema"] not in documents:
                        yield f"{entry['schema']} is not a file of docs/ucp"
        return
    if schema in ("ucp-error", "outcome"):
        yield from errors(document, UCP + "common/types/error_response.json")
    if schema == "ucp-error":
        return
    if schema not in capacity["$defs"]:
        yield f"{schema} is not a $def of capacity.json"
        return
    yield from errors(document, f"{BASE}capacity.json#/$defs/{schema}")
    envelope = document if schema.startswith("ucp_") else document.get("ucp")
    if envelope:
        yield from errors(envelope, UCP + "ucp.json#/$defs/" + envelope["status"])


def check_refusals(samples):
    """Break real samples: a check that accepts anything fails here."""
    def broken(name, change):
        document = copy.deepcopy(samples[name])
        change(document)
        if not list(check_sample(name, document)):
            yield f"{name}: a broken copy was accepted"

    def move_schema(d):
        d["ucp"]["capabilities"]["io.github.chussenot.platform.capacity"][0]["schema"] = "https://evil.example/capacity.json"

    yield from broken("profile__business", lambda d: d["ucp"].pop("services"))
    yield from broken("profile__business", move_schema)
    yield from broken("ucp-error__incompatible", lambda d: d["messages"][0].pop("severity"))
    yield from broken("outcome__incompatible", lambda d: d["messages"][0].update(severity="recoverable"))
    yield from broken("ucp_success__negotiated", lambda d: d.update(capabilities={}))
    yield from broken("error__header", lambda d: d.update(status=400))


directory, wanted = Path(sys.argv[1]), sys.argv[2:]
samples = {path.stem: load(path) for path in sorted(directory.glob("*.json"))}
problems = list(check_files())
problems += [f"no sample of {schema}" for schema in wanted if not any(n.startswith(schema + "__") for n in samples)]
problems += [f"{name}: {problem}" for name, document in samples.items() for problem in check_sample(name, document)]
problems = problems or list(check_refusals(samples))
for problem in problems:
    print("ucp_test:", problem, file=sys.stderr)
if problems:
    sys.exit(1)
print(f"ucp_test: ok, {len(samples)} samples")
PY
uvx --quiet --with "$JSONSCHEMA" --with "$OPENAPI_SPEC_VALIDATOR" python -I "$tmp/check.py" "$tmp/samples" "${samples[@]}"
