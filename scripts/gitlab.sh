#!/usr/bin/env bash
# The GitLab of the kind cluster as a second remote of this repository.
#
#   scripts/gitlab.sh token   make an administrator token if the kept one no longer works,
#                             and keep it in ~/.config/a2p/gitlab-token, outside the repository
#   scripts/gitlab.sh push    the same, then create the project root/a2p if it is missing,
#                             point the remote `gitlab` at it, and push main, the current
#                             branch and the tags; refused while GitLab's main has commits
#                             GitHub's lacks
#   scripts/gitlab.sh pull    bring what was merged in GitLab back: merge its main into the
#                             checked-out branch, and push that branch to GitLab. A pull
#                             request then takes it to GitHub
#   scripts/gitlab.sh secret  the same token as the Secret crossplane-system/gitlab-token,
#                             which Crossplane's provider for GitLab reads
#   scripts/gitlab.sh pipeline   the last pipeline of root/a2p, its jobs and the end of
#                             their logs (BRANCH=name: the last one of that branch)
#   scripts/gitlab.sh groups  the groups GitLab has, those being removed left out
#   scripts/gitlab.sh url     the address of GitLab from this machine
#   scripts/gitlab.sh api PATH [curl options]   a call to GitLab's API with the kept token
#
# The token never goes into git, a remote's URL or a command line: git and curl read it
# from the file. A new cluster has a new GitLab: run `push` again.
set -euo pipefail

name="${KIND_CLUSTER:-a2p}"
store="${XDG_CONFIG_HOME:-$HOME/.config}/a2p/gitlab-token"
cd "$(dirname "$0")/.."
k() { kubectl --context "kind-$name" "$@"; }

# GitLab's Service is a NodePort (platform/gitlab/gitlab.yaml): the node's address answers.
address() {
  local ip
  ip="$(docker inspect "$name-control-plane" --format '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' | awk '{print $1}')"
  [ -n "$ip" ] || { echo "no cluster $name: scripts/platform.sh up" >&2; exit 1; }
  echo "http://$ip:30080"
}

# api PATH [curl options]: the token goes to curl on its standard input, not its arguments.
# Not through the session's proxy, which does not lead to the cluster.
api() {
  local path="$1"
  shift
  printf 'header = "PRIVATE-TOKEN: %s"\n' "$(cat "$store")" | curl --config - --noproxy '*' -fsS "$@" "$url/api/v4/$path"
}

token() {
  if [ -s "$store" ] && api personal_access_tokens/self >/dev/null 2>&1; then
    echo "token: the one in $store works"
    return
  fi
  k -n gitlab rollout status deployment/gitlab --timeout=30m >/dev/null
  mkdir -p "$(dirname "$store")"
  local made
  # root is the administrator; `api` also allows git over HTTP.
  made="$(k -n gitlab exec deploy/gitlab -- gitlab-rails runner \
    'puts User.find_by_username("root").personal_access_tokens.create!(name: "a2p session", scopes: [:api], expires_at: 30.days.from_now).token' | tail -1)"
  case "$made" in glpat-*) ;; *) echo "GitLab did not give a token" >&2; exit 1 ;; esac
  (umask 077 && printf '%s\n' "$made" >"$store")
  api personal_access_tokens/self >/dev/null
  echo "token: a new one, valid 30 days, in $store"
}

# The remote `gitlab`, at today's address.
remote() {
  git remote get-url gitlab >/dev/null 2>&1 || git remote add gitlab "$url/root/a2p.git"
  git remote set-url gitlab "$url/root/a2p.git"
  # For this address only: no proxy, and the user and token read from the file at each use.
  git config "http.$url.proxy" ""
  git config --replace-all "credential.$url.helper" \
    "!f() { echo username=root; echo \"password=\$(cat '$store')\"; }; f"
}

# The commit GitLab's main is at, fetched; nothing for an empty project.
gitlab_main() {
  local commit
  # `set -e` does not reach a function called in $(...).
  commit="$(git ls-remote gitlab refs/heads/main | cut -f1)" || return
  [ -z "$commit" ] || git fetch --quiet gitlab main || return
  echo "$commit"
}

case "${1:-}" in
  url)
    address
    ;;
  api)
    url="$(address)"
    shift
    api "$@"
    ;;
  token)
    url="$(address)"
    token
    ;;
  secret)
    url="$(address)"
    token
    # Without the newline the file ends with: the provider sends the value as a header.
    tr -d '\n' <"$store" | k -n crossplane-system create secret generic gitlab-token \
      --from-file=token=/dev/stdin --dry-run=client -o yaml | k apply -f - >/dev/null
    echo "secret: crossplane-system/gitlab-token holds the token"
    ;;
  groups)
    url="$(address)"
    api 'groups?per_page=100' | jq -r '.[] | select(.marked_for_deletion_on == null) | .full_path'
    ;;
  pipeline)
    url="$(address)"
    pipeline="$(api "projects/root%2Fa2p/pipelines?per_page=1${BRANCH:+&ref=$BRANCH}" | jq -r '.[0].id // empty')"
    [ -n "$pipeline" ] || { echo "root/a2p has no such pipeline" >&2; exit 1; }
    api "projects/root%2Fa2p/pipelines/$pipeline" | jq -r '"pipeline \(.id): \(.status), \(.source) on \(.ref) at \(.sha[0:7])"'
    api "projects/root%2Fa2p/pipelines/$pipeline/jobs" | jq -r '.[] | "\(.id) \(.status) \(.name)"' | while read -r job status title; do
      echo "--- $title: $status"
      # Without the times, colours and section marks of the raw log.
      api "projects/root%2Fa2p/jobs/$job/trace" |
        sed -E 's/^[0-9T:.-]+Z [0-9]{2}[OE][+ ]?//; s/\x1b\[[0-9;]*[mK]//g; /section_(start|end):/d; /^\r?$/d' | tail -25
    done
    ;;
  push)
    url="$(address)"
    token
    # No pipeline but .gitlab-ci.yml's. Fast-forward merges, so that GitLab adds no commit
    # of its own, and no squashing, which would replace the author of an agent's request.
    # GitLab redirects the former path of a renamed project: that is not root/a2p.
    api projects/root%2Fa2p 2>/dev/null | jq -e '.path_with_namespace == "root/a2p"' >/dev/null 2>&1 ||
      api projects --data name=a2p --data visibility=private --data auto_devops_enabled=false >/dev/null
    api projects/root%2Fa2p --request PUT --data merge_method=ff --data squash_option=never >/dev/null
    remote
    refs=()
    main="${GITLAB_MAIN:-refs/remotes/origin/main}" # another commit: for scripts/e2e.sh
    if git rev-parse -q --verify "$main" >/dev/null; then
      theirs="$(gitlab_main)"
      if [ -n "$theirs" ] && ! git merge-base --is-ancestor "$theirs" "$main"; then
        echo "GitLab's main has commits GitHub's main lacks; nothing was pushed:" >&2
        git --no-pager log --oneline -20 "$main..$theirs" >&2
        echo "bring them to GitHub with 'scripts/gitlab.sh pull' and a pull request; if that is done, 'git fetch origin'" >&2
        exit 1
      fi
      refs+=("$main:refs/heads/main")
    fi
    branch="$(git branch --show-current)"
    if [ -n "$branch" ] && [ "$branch" != main ]; then refs+=("refs/heads/$branch:refs/heads/$branch"); fi
    # push.negotiate, set on a cloud machine, fails against an empty repository.
    git -c push.negotiate=false push --tags gitlab "${refs[@]}"
    echo "pushed to $url/root/a2p (remote: gitlab)"
    ;;
  pull)
    branch="$(git branch --show-current)"
    case "$branch" in
      "" | main) echo "check out a branch other than main: a pull request takes it to GitHub" >&2; exit 1 ;;
    esac
    url="$(address)"
    token
    remote
    theirs="$(gitlab_main)"
    [ -n "$theirs" ] || { echo "GitLab has no main: scripts/gitlab.sh push" >&2; exit 1; }
    git merge --ff --no-edit -m "Merge GitLab's main into $branch" "$theirs"
    git push gitlab "refs/heads/$branch:refs/heads/$branch"
    echo "$branch has GitLab's main, here and in GitLab: open its pull request on GitHub"
    ;;
  *)
    sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
