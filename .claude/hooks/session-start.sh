#!/bin/bash
# SessionStart hook for a Claude Code cloud session: turn a fresh container into
# the contributor machine docs/how-to/development.md describes, so `mise run
# check`, `bd`, `pact`, `recount`, `openspec`, `cog` and the Ponytail plugin all
# work from the session's first command.
#
# Runs only in the cloud (CLAUDE_CODE_REMOTE=true); a laptop keeps its own setup.
# Idempotent: every step is skipped or a no-op when already done, and the
# container is snapshotted after the hook, so a later session pays only for
# what changed.
#
#   1. mise, pinned, from its GitHub release, checked against its sha256.
#   2. The tools mise.toml pins, installed from mise.lock (`locked = true`):
#      every download is a recorded URL with its checksum, so nothing asks
#      api.github.com, which the sandbox answers for this repository only.
#      mise's shims go on PATH for the rest of the session.
#   3. The beads database. A clone carries .beads/config.yaml and the committed
#      export .beads/issues.jsonl, never the database: `bd bootstrap` builds it
#      from the export (never `bd init`, which rewrites the instruction files),
#      and the import catches a snapshotted container up with a newer export.
#      Then the git hooks, which a clone carries but does not activate, and
#      pact's runtime directory.
#   4. The Ponytail Claude Code plugin. .claude/settings.json declares it
#      (marketplace pinned to a tag, plugin enabled), but a declaration does not
#      fetch anything: this installs it at user scope, outside the repository.
#   5. `bd prime`, the beads workflow context. .claude/settings.json runs it
#      for local sessions; in the cloud it runs here instead, because hooks of
#      one event run in parallel and bd does not exist until step 2 is done.
#   6. A probe of the hosts the work depends on, handed to the session as
#      context, so a blocked host is known before a task needs it.
#   7. The Docker daemon, when the image ships one: nothing starts it in a cloud
#      container. Never fatal: a session without Docker does everything else.
#      Then the kind cluster, only if the environment sets A2P_KIND=up
#      (scripts/kind.sh up): created, or started again after a restart. With
#      A2P_KIND=platform, also Argo CD and Crossplane (scripts/platform.sh up).
#   8. The disk: trim the Go build cache entries unused for 120 minutes, which
#      running builds do not need, and report the free space (scripts/trim.sh).
#   9. The resource sampler (scripts/resources.py): disk, memory, CPU and I/O
#      every 10 seconds, for `mise run resources` and the agent diagnosis.
set -euo pipefail

if [ "${CLAUDE_CODE_REMOTE:-}" != "true" ]; then
  exit 0
fi

# Stdout is the hook's answer to Claude Code and carries one JSON object; every
# step below writes to stderr, which is the hook's log.
exec 3>&1 1>&2

MISE_VERSION="2026.12.10"
# From the release's SHASUMS256.txt. A bump changes the version and both sums.
MISE_SHA256_X64="05e5e54d05d5babc491f7eae3173a55d73a17101c0391d0d9102b09578db1119"
MISE_SHA256_ARM64="a80d4acd501f0e48daee4d6575d77fbcc73148d6fbef2f95d2c4777e3f13cc57"
PONYTAIL_MARKETPLACE="DietrichGebert/ponytail#v5.4.0" # keep the ref in step with .claude/settings.json

root="${CLAUDE_PROJECT_DIR:-$(cd "$(dirname "$0")/../.." && pwd)}"
cd "$root"

log() { printf '[session-start] %s\n' "$*" >&2; }

export MISE_YES=1 # never prompt (trust, install)
export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"

# Every later shell of the session sees the same environment. The single quotes
# are deliberate: $HOME and $PATH expand when the session sources the file.
# shellcheck disable=SC2016
if [ -n "${CLAUDE_ENV_FILE:-}" ]; then
  {
    echo 'export MISE_YES=1'
    echo 'export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"'
  } >>"$CLAUDE_ENV_FILE"
fi

# 1. mise, pinned and verified.
if [ "$(mise --version 2>/dev/null | cut -d' ' -f1)" != "$MISE_VERSION" ]; then
  case "$(uname -m)" in
    x86_64) arch=x64 sum="$MISE_SHA256_X64" ;;
    aarch64 | arm64) arch=arm64 sum="$MISE_SHA256_ARM64" ;;
    *) log "no pinned mise for $(uname -m)"; exit 1 ;;
  esac
  log "installing mise $MISE_VERSION ($arch)"
  tmp=$(mktemp -d)
  curl -fsSL --retry 3 -o "$tmp/mise.tar.gz" \
    "https://github.com/jdx/mise/releases/download/v${MISE_VERSION}/mise-v${MISE_VERSION}-linux-${arch}.tar.gz"
  echo "$sum  $tmp/mise.tar.gz" | sha256sum --check --status \
    || { log "mise $MISE_VERSION: checksum mismatch, refusing to install"; exit 1; }
  tar -xzf "$tmp/mise.tar.gz" -C "$tmp"
  mkdir -p "$HOME/.local/bin"
  install -m 0755 "$tmp/mise/bin/mise" "$HOME/.local/bin/mise"
  rm -rf "$tmp"
fi
mise trust --quiet mise.toml
log "$(mise --version | head -1)"

# 2. The pinned tools, from mise.lock.
mise install
mise reshim
log "go $(go env GOVERSION), $(bd --version | head -1), $(pact --version 2>/dev/null | head -1), $(recount --version 2>/dev/null), openspec $(openspec --version), $(cog --version)"

# 3. The beads database, then bd's git hooks. The grep drops bd's advice about
#    .beads permissions, which the chmod has already taken.
chmod 700 .beads
git config beads.role >/dev/null 2>&1 || git config beads.role maintainer
bd bootstrap --non-interactive 2>&1 | grep -v -e '^$' -e 'permissions 0755' | sed 's/^/[bd bootstrap] /' || true
if [ -f .beads/issues.jsonl ]; then
  # BD_GIT_HOOK=1: no export back over the file the import is reading.
  BD_GIT_HOOK=1 bd import .beads/issues.jsonl 2>&1 | grep -v -e '^$' -e 'permissions 0755' | sed 's/^/[bd import] /' || true
fi
# --beads: git runs the hooks of .beads/hooks, where the project's commit-msg is.
# The default target, .git/hooks, would leave that one out.
bd hooks install --beads >/dev/null 2>&1 || log "bd hooks install failed; git hooks are not active"
# pact's runtime directory, ignored by git; without it `pact doctor` calls a
# fresh clone uninitialised.
mkdir -p .pact/leases

# 4. Ponytail, unless already installed and enabled.
if claude plugin list --json 2>/dev/null | python3 -I -c '
import json, sys
plugins = json.load(sys.stdin)
sys.exit(0 if any(p.get("id") == "ponytail@ponytail" and p.get("enabled") for p in plugins) else 1)
'; then
  log "ponytail plugin already installed"
else
  log "installing the ponytail plugin from $PONYTAIL_MARKETPLACE"
  claude plugin install ponytail --marketplace "$PONYTAIL_MARKETPLACE" --scope user -y 2>&1 | sed 's/^/[ponytail] /' \
    || log "ponytail install failed; run: claude plugin install ponytail --marketplace $PONYTAIL_MARKETPLACE"
fi

# 5. The beads workflow context.
prime="$(bd prime 2>/dev/null || true)"

# 6. The network. The environment's egress policy decides which hosts answer;
#    each host below is one the work depends on.
blocked=""
for h in github.com proxy.golang.org sum.golang.org dl.google.com dl.k8s.io get.helm.sh nodejs.org registry.npmjs.org pypi.org files.pythonhosted.org releases.hashicorp.com registry.terraform.io; do
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 6 "https://$h/" 2>/dev/null || true)
  case "$code" in 000 | "") blocked="$blocked $h" ;; esac
done
if [ -n "$blocked" ]; then
  network="blocked by the egress policy:$blocked. Go modules need proxy.golang.org and sum.golang.org, the docs build pypi.org and files.pythonhosted.org, the pinned tools github.com, dl.google.com, dl.k8s.io, get.helm.sh, nodejs.org, registry.npmjs.org and releases.hashicorp.com, the check of terraform/ registry.terraform.io; the environment's allowed domains are the fix (docs/how-to/development.md, Cloud sessions)."
else
  network="every host the work depends on answers (GitHub releases, Go module proxy, npm, PyPI, Terraform)."
fi
log "network: $network"

# 7. The Docker daemon. It must trust the session's proxy CA to pull images.
if ! command -v dockerd >/dev/null 2>&1; then
  docker="not installed in this image."
else
  if ! docker info >/dev/null 2>&1; then
    log "starting dockerd (log: /tmp/dockerd.log)"
    ca=/root/.ccr/ca-bundle.crt
    if [ -f "$ca" ]; then export SSL_CERT_FILE="$ca"; fi
    # setsid and closed fds: the daemon must outlive the hook, and must not
    # hold the hook's stdout open.
    setsid nohup dockerd >/tmp/dockerd.log 2>&1 3>&- </dev/null &
    for _ in $(seq 30); do
      if docker info >/dev/null 2>&1; then break; fi
      sleep 1
    done
  fi
  if docker info >/dev/null 2>&1; then
    docker="the daemon is running. A process inside a container has no outbound network unless it is given the session proxy and CA (/root/.ccr/README.md); limits and kind: docs/how-to/run-containers.md."
  else
    docker="dockerd did not start; see /tmp/dockerd.log."
  fi
fi
log "docker: $docker"

kind=""
if [ "${A2P_KIND:-}" = up ] || [ "${A2P_KIND:-}" = platform ]; then
  # GitLab takes minutes to start: the session does not wait for the applications.
  if [ "$A2P_KIND" = up ]; then start="scripts/kind.sh up"; else start="scripts/platform.sh up --no-wait"; fi
  # shellcheck disable=SC2086 # two words on purpose
  if out="$(timeout 600 $start 2>&1)"; then
    kind=" kind: the cluster a2p is ready (kubectl context kind-a2p); a pod's image must be loaded first (scripts/kind.sh load IMAGE)."
    if [ "$A2P_KIND" = platform ]; then kind="$kind Argo CD runs in it and is starting Crossplane and GitLab, from the main of the cluster's GitLab (scripts/platform.sh status; GitLab needs several minutes)."; fi
  else
    kind=" kind: $start failed: $(printf '%s' "$out" | tail -3 | tr '\n' ' ')"
  fi
  log "$kind"
fi

# 8. The disk. Never fatal.
disk="$(scripts/trim.sh --apply --cache-only 2>&1 | tr '\n' ' ')" || disk="trim failed: $disk"
log "disk: $disk"

# 9. The resource sampler; a second one exits at once. Same care with the fds.
setsid nohup scripts/resources.py sample >/dev/null 2>&1 3>&- </dev/null &

log "done"

context="[session-start] mise and every tool mise.toml pins (go, golangci-lint, bd, pact, recount, openspec, cog, shellcheck, uv, kind, kubectl, jq) are on PATH through mise's shims; the beads database is bootstrapped from .beads/issues.jsonl; the ponytail plugin is installed. network: $network docker: $docker$kind disk: $disk \`mise run resources\` shows disk, memory, CPU and I/O.

$prime"
printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":%s}}\n' \
  "$(printf '%s' "$context" | python3 -I -c 'import json,sys; print(json.dumps(sys.stdin.read()))')" >&3
