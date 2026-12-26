#!/usr/bin/env bash
# Checks what the server says against the published schemas, once per version of the
# capability: the real answers that the tests named TestSamples of any package write into
# $A2P_SAMPLES/<version>/, one file each, named <schema>__<name>.json. <schema> is a $def of
# docs/ucp/<version>/capacity.json, or `profile` or `ucp-error`, which are UCP's own schemas.
# Also checks those files themselves, the authority of the addresses in the profile, and
# that a broken sample is refused. No schema is fetched: every $ref is resolved from the
# files of the repository.
#
# The catalog (docs/catalog/v1) is checked the same way, apart: it is not a version of the
# capability. TestCatalogSamples writes its answers into $A2P_CATALOG_SAMPLES, named alike after
# a $def of catalog.json. There must be a sample of each answer and of each code of an error, and
# a copy of each with a member that the schema does not name must be refused.
set -euo pipefail
cd "$(dirname "$0")/.."

# There must be a sample of each, in every version. Add a $def here with the first answer that has it.
samples=(profile ucp-error ucp_success ucp_error outcome error
  create_request change_request release_request kinds_answer capacities_answer capacity_answer receipt_answer history_answer)

# mise sets the pins in a task; a direct call reads them from mise.toml.
pin() { grep -oE -m1 "\"$1(\[[a-z-]+\])?==[0-9.]+\"" mise.toml | tr -d '"'; }
JSONSCHEMA="${JSONSCHEMA:-$(pin jsonschema)}"
OPENAPI_SPEC_VALIDATOR="${OPENAPI_SPEC_VALIDATOR:-$(pin openapi-spec-validator)}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/samples" "$tmp/catalog"
A2P_SAMPLES="$tmp/samples" A2P_CATALOG_SAMPLES="$tmp/catalog" scripts/with-postgres.sh go test -count=1 -run '^Test(Catalog)?Samples$' ./...

cat >"$tmp/check.py" <<'PY'
import copy, ipaddress, json, sys
from pathlib import Path
from urllib.parse import urlsplit

from jsonschema import Draft202012Validator
from openapi_spec_validator import validate as validate_openapi
from referencing import Registry
from referencing.jsonschema import DRAFT202012

OFFICIAL = Path("internal/ucp/testdata/ucp-v2026-08-25")
PUBLISHED = Path("docs/ucp")
UCP = "https://ucp.dev/schemas/"
VERSIONS = sorted(path.name for path in PUBLISHED.iterdir() if path.is_dir())


def load(path):
    return json.loads(path.read_text())


def base(version):
    return f"https://chussenot.github.io/a2p/ucp/{version}/"


# The files of every version: the profile declares them all, whatever version a sample is of.
schemas = {s["$id"]: s for s in map(load, OFFICIAL.rglob("*.json"))}
schemas |= {base(v) + "capacity.json": load(PUBLISHED / v / "capacity.json") for v in VERSIONS}
documents = schemas | {base(v) + "rest.openapi.json": load(PUBLISHED / v / "rest.openapi.json") for v in VERSIONS}
# The catalog, which is no version of the capability: the profile must not name its files.
CATALOG = Path("docs/catalog/v1")
CATALOG_BASE = "https://chussenot.github.io/a2p/catalog/v1/"
catalog = load(CATALOG / "catalog.json")
# A registry without `retrieve`: a $ref to anything else is an error, not a request.
registry = Registry().with_resources((uri, DRAFT202012.create_resource(d)) for uri, d in (
    documents | {CATALOG_BASE + "catalog.json": catalog, CATALOG_BASE + "rest.openapi.json": load(CATALOG / "rest.openapi.json")}).items())
# The version whose samples are checked.
BASE = capacity = None


def use(version):
    global BASE, capacity
    BASE = base(version)
    capacity = schemas[BASE + "capacity.json"]
    if capacity["$id"] != BASE + "capacity.json" or capacity["version"] != version:
        yield f"capacity.json is in the directory of {version}, and says it is {capacity['$id']}, version {capacity['version']}"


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
    for version in VERSIONS:
        yield from use(version)
        for name, definition in capacity["$defs"].items():
            for example in definition.get("examples", []):
                if found := errors(example, f"{BASE}capacity.json#/$defs/{name}"):
                    yield f"{version}/capacity.json: the example of {name}: {found}"
        openapi = PUBLISHED / version / "rest.openapi.json"
        if load(openapi)["info"]["version"] != version:
            yield f"{openapi} is of another version"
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
    # An envelope of another version: each version is checked against its own files.
    yield from broken("ucp_success__negotiated", lambda d: d["capabilities"][capacity["name"]][0].update(version="2000-01-01"))
    yield from broken("error__header", lambda d: d.update(status=400))


def objects(node, member=""):
    """Every object of an answer of the catalog that its schema closes: all but the parameters."""
    if isinstance(node, dict) and member != "parameters":
        yield node
        for name, child in node.items():
            yield from objects(child, name)
    if isinstance(node, list):
        for child in node:
            yield from objects(child)


def check_catalog(directory):
    """The files of docs/catalog/v1, and the answers that TestCatalogSamples wrote."""
    def invalid(name, document):
        schema = name.split("__")[0]
        if schema not in catalog["$defs"]:
            return [f"{schema} is not a $def of catalog.json"]
        return errors(document, f"{CATALOG_BASE}catalog.json#/$defs/{schema}")

    Draft202012Validator.check_schema(catalog)
    if catalog["$id"] != CATALOG_BASE + "catalog.json" or catalog["version"] != "v1":
        yield f"catalog.json says it is {catalog['$id']}, version {catalog['version']}"
    openapi = CATALOG / "rest.openapi.json"
    for ref in refs(load(openapi)):
        registry.resolver(CATALOG_BASE + "rest.openapi.json").lookup(ref)
    if load(openapi)["info"]["version"] != "v1":
        yield f"{openapi} is of another version"
    validate_openapi(load(openapi), base_uri=openapi.resolve().as_uri())
    samples = {path.stem: load(path) for path in sorted(directory.glob("*.json"))}
    samples |= {f"{name}__example-{i}": example
                for name, definition in catalog["$defs"].items() for i, example in enumerate(definition.get("examples", []))}
    codes = catalog["$defs"]["error"]["properties"]["code"]["enum"]
    for wanted in ["capacities_answer__", "kinds_answer__"] + [f"error__{status}-{code}" for status, code in zip((400, 401, 404, 405, 500, 503), codes)]:
        if not any(name.startswith(wanted) for name in samples if "__example-" not in name):
            yield f"no sample {wanted}"
    entries = 0
    for name, document in samples.items():
        yield from (f"{name}: {problem}" for problem in invalid(name, document))
        entries += len(document.get("capacities", []))
        # Break it: no object takes a member that is not named, or lacks one that is required.
        for i, closed in enumerate(objects(document)):
            for member in ["unnamed", *closed]:
                broken = copy.deepcopy(document)
                target = list(objects(broken))[i]
                if member == "unnamed":
                    target[member] = 1
                elif member in ("next", "observed_at", "connection", "merge_request"):
                    continue
                else:
                    del target[member]
                if not invalid(name, broken):
                    yield f"{name}: a copy {'with' if member == 'unnamed' else 'without'} {member} in its object {i} was accepted"
    if not entries:
        yield "no sample has a Capacity"
    counts.append(f"{len(samples)} samples and examples of the catalog")


directory, wanted, counts = Path(sys.argv[1]), sys.argv[2:], []
problems = list(check_files()) + list(check_catalog(directory.parent / "catalog"))
if (found := sorted(path.name for path in directory.iterdir())) != VERSIONS:
    problems.append(f"the samples are of the versions {found}, and docs/ucp has {VERSIONS}")
for version in VERSIONS:
    samples = {path.stem: load(path) for path in sorted((directory / version).glob("*.json"))}
    counts.append(f"{len(samples)} samples of {version}")
    found = list(use(version))
    found += [f"no sample of {schema}" for schema in wanted if not any(n.startswith(schema + "__") for n in samples)]
    found += [f"{name}: {problem}" for name, document in samples.items() for problem in check_sample(name, document)]
    found = found or list(check_refusals(samples))
    problems += [f"{version}: {problem}" for problem in found]
for problem in problems:
    print("ucp_test:", problem, file=sys.stderr)
if problems:
    sys.exit(1)
print("ucp_test: ok,", ", ".join(counts))
PY
uvx --quiet --with "$JSONSCHEMA" --with "$OPENAPI_SPEC_VALIDATOR" python -I "$tmp/check.py" "$tmp/samples" "${samples[@]}"
