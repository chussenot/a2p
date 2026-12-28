#!/usr/bin/env bash
# The GitLab of the kind cluster: the source of what Argo CD installs, and a second remote of
# this repository. Its main is GitHub's main plus what agents requested and the owner merged.
#
#   scripts/gitlab.sh token   make an administrator token if the kept one no longer works,
#                             and keep it in ~/.config/a2p/gitlab-token, outside the repository
#   scripts/gitlab.sh push    the same, then create the project root/a2p if it is missing,
#                             point the remote `gitlab` at it, load the images that the
#                             commit needs, and push the current branch, the tags and main:
#                             GitHub's main, merged with what GitLab's main has of its own.
#                             GITLAB_MAIN=HEAD sends another commit, for good: a commit that
#                             reverts it is the way back. GITLAB_MAIN=FILE sends a backup.
#                             A new GitLab is not filled with a commit that lacks a requested
#                             resource that lives in the cluster, which would destroy it;
#                             `push --accept-removal` does it all the same
#   scripts/gitlab.sh main    fetch GitLab's main and print its commit
#   scripts/gitlab.sh backup FILE   write GitLab's main to FILE, a git bundle
#   scripts/gitlab.sh argocd  give Argo CD a new token that can only read root/a2p, and delete
#                             the former one (--if-needed: when it has none, or it ends within
#                             30 days)
#   scripts/gitlab.sh secret  the administrator's token as the Secret crossplane-system/gitlab-token,
#                             which Crossplane's provider for GitLab reads
#   scripts/gitlab.sh pipeline   the last pipeline of root/a2p, its jobs and the end of
#                             their logs (BRANCH=name: the last one of that branch)
#   scripts/gitlab.sh groups  the groups GitLab has, those being removed left out
#   scripts/gitlab.sh url     the address of GitLab from this machine
#   scripts/gitlab.sh api PATH [curl options]   a call to GitLab's API with the kept token
#
# No token goes into git, a remote's URL or a command line: git and curl read the
# administrator's from the file, Argo CD's goes through pipes.
set -euo pipefail
shopt -s inherit_errexit # a failure inside $(...) counts too

name="${KIND_CLUSTER:-a2p}"
store="${XDG_CONFIG_HOME:-$HOME/.config}/a2p/gitlab-token"
# Argo CD's address of the project, as in platform/root.yaml.
source=http://gitlab.gitlab.svc/root/a2p.git
from="$PWD" # what a relative file name is relative to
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

# prepare_main COMMIT [--accept-removal]: sets `target`, what GitLab's main becomes, and
# makes the cluster ready for it.
prepare_main() {
  local sent="$1" theirs missing
  if ! grep -q "repoURL: $source\$" <<<"$(git show "$sent:platform/root.yaml")"; then
    echo "nothing was sent: platform/root.yaml of $sent does not read $source, and Argo CD would stop following it" >&2
    return 1
  fi
  theirs="$(gitlab_main)"
  if [ -z "$theirs" ]; then
    missing="$(missing_requests "$sent")"
    if [ -n "$missing" ]; then
      echo "GitLab is empty, and the commit to send lacks what agents requested and the cluster has:" >&2
      echo "$missing" >&2
      if [ "${2:-}" != --accept-removal ]; then
        echo "nothing was sent, as Argo CD and Terraform would destroy it. Send GitLab's backup (GITLAB_MAIN=FILE $0 push)," >&2
        echo "with a commit that adds what it lacks too; or destroy it: $0 push --accept-removal" >&2
        return 1
      fi
      echo "these will be destroyed" >&2
    fi
    target="$sent"
  elif git merge-base --is-ancestor "$theirs" "$sent"; then
    target="$sent"
  elif git merge-base --is-ancestor "$sent" "$theirs"; then
    target="$theirs"
  else
    local merged
    if ! merged="$(git merge-tree --write-tree --name-only --no-messages "$theirs" "$sent")"; then
      echo "nothing was sent: GitLab's main and the commit to send both changed" >&2
      tail -n +2 <<<"$merged" >&2
      return 1
    fi
    # GitLab's main first: the history of what is provisioned.
    target="$(git commit-tree "$merged" -p "$theirs" -p "$sent" -m "Merge GitHub's main into GitLab's")"
  fi
  # The node cannot download: what Argo CD and the jobs will run must be there before they do.
  if [ -z "$theirs" ] || ! git diff --quiet "$theirs" "$target" -- platform terraform .gitlab-ci.yml; then
    local tree
    tree="$(mktemp -d)"
    git archive "$target" platform terraform .gitlab-ci.yml | tar -x -C "$tree"
    scripts/platform.sh load "$tree"
    rm -rf "$tree"
  fi
}

# The files of what agents requested and that lives in the cluster, when COMMIT lacks them.
missing_requests() {
  local live path crds
  live="$(k get namespaces -o name | sed -n 's,^namespace/a2p-ns-,terraform/platform/capacity/,p')"
  # Not inside a test: a call that failed is not "none".
  crds="$(k get crd -o name)"
  if [[ "$crds" == *"/applications.argoproj.io"* ]]; then
    # Each says itself who applied it from which file, and which chart it has.
    live+=$'\n'"$(k -n argocd get applications.argoproj.io -o json | jq -r '.items[] |
      ((.metadata.annotations // {})["argocd.argoproj.io/tracking-id"] // ":" | split(":")[0]) as $parent |
      (.spec.source.path // "" | ltrimstr("platform/")) as $chart | .spec.source.helm.valuesObject.name as $name |
      if ($parent | startswith("a2p-placement-")) then "capacity/argocd/\($parent | ltrimstr("a2p-placement-"))/\($chart)/\($name)"
      elif ($parent | startswith("a2p-")) then "platform/\($parent)/\($name)" else empty end')"
  fi
  if [[ "$crds" == *"/groups.groups.gitlab.m.crossplane.io"* ]]; then
    live+=$'\n'"$(k -n a2p-groups get groups.groups.gitlab.m.crossplane.io -o name | sed -n 's,.*/a2p-group-,platform/a2p-groups/,p')"
  fi
  for path in $live; do
    git cat-file -e "$1:$path.json" 2>/dev/null || echo "$path.json"
  done
}

# The kinds that a2p has Crossplane make in GitLab.
kinds="groups.groups.gitlab.m.crossplane.io runners.instance.gitlab.m.crossplane.io"
# forget_numbers INSTALLED: Crossplane finds what it made by GitLab's number for it. Another GitLab
# gives the same numbers to others, so that one object would take over what belongs to another: the
# runner that applies, opened to every branch. Without its number, each one that was made before
# this GitLab was installed is made again.
forget_numbers() {
  local crds kind objects made="" patch status namespace object left
  crds="$(k get crd -o name)"
  for kind in $kinds; do
    [[ "$crds" == *"/$kind"* ]] || continue
    objects="$(k get "$kind" --all-namespaces -o json | jq -r --arg kind "$kind" --arg installed "$1" '
      def seconds: sub("\\..*"; "Z") | fromdate;
      .items[].metadata | (.annotations["crossplane.io/external-create-succeeded"] // "") as $made |
      select($made == "" or ($made | seconds) < ($installed | seconds)) | "\($kind) \(.namespace) \(.name)"')"
    [ -z "$objects" ] || made+="$objects"$'\n'
  done
  [ -n "$made" ] || return 0
  # A parent's number is read again from its name, else from its status: so it goes last.
  for patch in '{"metadata": {"annotations": {"crossplane.io/external-name": null}}}' '{"status": {"atProvider": null}}' '{"spec": {"forProvider": {"parentId": null}}}'; do
    status=()
    [[ "$patch" != *atProvider* ]] || status=(--subresource status)
    while read -r kind namespace object; do
      [ -n "$object" ] || continue
      [[ "$patch" != *parentId* || "$kind" == groups.* ]] || continue
      k -n "$namespace" patch "$kind" "$object" "${status[@]}" --type merge --patch "$patch" >/dev/null || {
        # One that was being deleted may be gone by now, and only that is no error.
        left="$(k -n "$namespace" get "$kind" "$object" --ignore-not-found -o name)"
        [ -z "$left" ] || exit 1
      }
    done <<<"$made"
  done
  echo "secret: GitLab is not the one of before, Crossplane makes its groups and runners again"
}

# Whether the token Argo CD has works for 30 days more.
argocd_has_token() {
  local id
  id="$(k -n argocd get secret a2p-repository --ignore-not-found -o json |
    jq -r '.metadata.annotations["a2p.chussenot.github.io/deploy-token"] // empty')"
  [ -n "$id" ] && api 'projects/root%2Fa2p/deploy_tokens?active=true&per_page=100' |
    jq -e --argjson id "$id" 'any(.[]; .id == $id and (.expires_at | sub("\\..*"; "Z") | fromdate) > now + 30 * 86400)' >/dev/null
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
    # One at a time: a second one would take the numbers that the first let Crossplane write.
    exec 9>"$store.lock"
    flock 9
    # Which GitLab this is: no two were installed at the same moment.
    installed="$(api user | jq -r .created_at)"
    known="$(k -n crossplane-system get secret gitlab-token --ignore-not-found -o json | jq -r '.metadata.annotations["a2p.chussenot.github.io/gitlab"] // empty')"
    # Before the provider has a token that works: until then it can make nothing.
    if [ "$known" != "$installed" ]; then forget_numbers "$installed"; fi
    # Without the newline the file ends with: the provider sends the value as a header.
    # Server-side: a client-side apply would repeat the token in an annotation.
    tr -d '\n' <"$store" | jq -Rs --arg installed "$installed" '{apiVersion: "v1", kind: "Secret",
        metadata: {name: "gitlab-token", namespace: "crossplane-system", annotations: {
          "a2p.chussenot.github.io/gitlab": $installed}},
        data: {token: @base64}}' |
      k apply --server-side --force-conflicts --field-manager=a2p -f - >/dev/null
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
    main="${GITLAB_MAIN:-refs/remotes/origin/main}"
    if file="$(cd "$from" && realpath -e "$main" 2>/dev/null)" && [ -f "$file" ]; then
      git fetch --quiet "$file" refs/remotes/gitlab/main
      main=FETCH_HEAD
    fi
    sent="$(git rev-parse --verify "$main^{commit}")"
    prepare_main "$sent" "${2:-}"
    # push.negotiate, set on a cloud machine, fails against an empty repository.
    # Never forced: a request merged in GitLab since prepare_main read its main refuses this.
    git -c push.negotiate=false push gitlab "$target:refs/heads/main" ||
      { echo "GitLab's main was not moved. If somebody merged there meanwhile, run this again" >&2; exit 1; }
    branch="$(git branch --show-current)"
    if [ -n "$branch" ] && [ "$branch" != main ]; then
      # What the cluster runs does not depend on it.
      git -c push.negotiate=false push --tags gitlab "refs/heads/$branch" ||
        echo "warning: main was sent, but not the branch $branch or a tag: see above" >&2
    fi
    echo "pushed to $url/root/a2p (remote: gitlab)"
    ;;
  main)
    url="$(address)"
    token >&2
    remote
    gitlab_main
    ;;
  backup)
    file="$(cd "$from" && realpath "${2:?usage: scripts/gitlab.sh backup FILE}")"
    url="$(address)"
    token
    remote
    commit="$(gitlab_main)" # not inside the test: a failure is not "none"
    if [ -z "$commit" ]; then
      echo "GitLab has no main: nothing to save"
      exit 0
    fi
    git bundle create --quiet "$file" refs/remotes/gitlab/main
    echo "GitLab's main is in $file"
    ;;
  argocd)
    url="$(address)"
    token
    if [ "${2:-}" = --if-needed ] && argocd_has_token; then
      echo "argocd: its token works"
      exit 0
    fi
    made="$(api projects/root%2Fa2p/deploy_tokens --data name=argocd --data 'scopes[]=read_repository' --data "expires_at=$(date -u -d '+90 days' +%F)")"
    id="$(jq -r .id <<<"$made")"
    # From where Argo CD fetches, and before it uses it: it hides a failed fetch for minutes.
    # shellcheck disable=SC2016 # expanded by the pod's shell
    if ! jq -r '.username, .token' <<<"$made" | k -n argocd exec -i deploy/argocd-repo-server -c argocd-repo-server -- timeout 60 sh -c '
      read -r U && read -r P && export U P &&
      GIT_TERMINAL_PROMPT=0 git -c credential.helper="!f() { echo username=\$U; echo password=\$P; }; f" ls-remote "$1" refs/heads/main' - "$source" >/dev/null; then
      api "projects/root%2Fa2p/deploy_tokens/$id" --request DELETE >/dev/null
      echo "argocd: the new token cannot read $source from Argo CD's repository server; it is deleted, and nothing changed" >&2
      exit 1
    fi
    # Server-side: a client-side apply would repeat the token in an annotation.
    jq --arg url "$source" '{apiVersion: "v1", kind: "Secret", metadata: {name: "a2p-repository", namespace: "argocd",
        labels: {"argocd.argoproj.io/secret-type": "repository"},
        annotations: {"a2p.chussenot.github.io/deploy-token": (.id | tostring), "a2p.chussenot.github.io/expires-at": .expires_at}},
      data: ({type: "git", url: $url, username: .username, password: .token} | map_values(@base64))}' <<<"$made" |
      k apply --server-side --force-conflicts --field-manager=a2p -f - >/dev/null
    former_tokens="$(api 'projects/root%2Fa2p/deploy_tokens?active=true&per_page=100' | jq --argjson id "$id" '.[] | select(.name == "argocd" and .id != $id) | .id')"
    for former in $former_tokens; do
      api "projects/root%2Fa2p/deploy_tokens/$former" --request DELETE >/dev/null
    done
    echo "argocd: a new token, read_repository only, until $(jq -r '.expires_at[:10]' <<<"$made")"
    ;;
  *)
    sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
