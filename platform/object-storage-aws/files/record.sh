#!/bin/sh
# What this cluster has had of a Capacity: the ConfigMap a2p-<uid>, which begin, made and end look at and write. That
# nothing is there proves no end: a cluster that was built again has nothing either. The environment has what the file
# on main says; the other arguments are the managed resources.
set -eu
command=$1
shift
place="a2p-place-$PLACEMENT"
this="$KIND/$NAME/$OWNER"

# recorded UID: whose Capacity it is, and whether it was made or has ended. A read that fails ends the job: it is not "nothing".
recorded() { kubectl get configmap "a2p-$1" --ignore-not-found --output 'jsonpath={.data.kind}/{.data.name}/{.data.owner}/{.data.state}'; }
had="$(recorded "$CAPACITY")"
role="$(kubectl --namespace "$place" get providerconfigs.aws.m.upbound.io place --output 'jsonpath={.spec.credentials.webIdentity.roleARN}')"

case "$had" in
  "" | "$this/made" | "$this/ended") ;;
  *)
    echo "a2p-$CAPACITY is of $had, and the file says $this" >&2
    exit 1
    ;;
esac
case "$role" in
  "arn:aws:iam::$ACCOUNT:role/"*) ;;
  *)
    why="the placement $PLACEMENT has the role $role, and the file says the account $ACCOUNT"
    echo "$why" >&2
    [ "$command" = end ] || exit 1
    # After a removal, Argo CD must not wait for ever: a2p reads that the end is not written down, and why.
    [ "$had" != "$this/made" ] || kubectl patch configmap "a2p-$CAPACITY" --type merge --patch "{\"data\":{\"refused\":\"$why\"}}"
    exit 0
    ;;
esac

case "$command" in
  begin)
    if [ "$had" = "$this/ended" ]; then
      echo "a2p-$CAPACITY has ended: a Capacity ends once" >&2
      exit 1
    fi
    # An access is for a storage and a namespace of its owner, which are there.
    if [ -n "${SERVICE:-}" ]; then
      storage="$(recorded "$SERVICE_UID")"
      if [ "$storage" != "object-storage/$SERVICE/$OWNER/made" ]; then
        echo "the storage $SERVICE of $OWNER is not in this cluster: a2p-$SERVICE_UID says '$storage'" >&2
        exit 1
      fi
      owner="$(kubectl get namespace "a2p-ns-$NAMESPACE" --output 'jsonpath={.metadata.annotations.a2p\.chussenot\.github\.io/owner}')"
      if [ "$owner" != "$OWNER" ]; then
        echo "the namespace a2p-ns-$NAMESPACE is not of $OWNER" >&2
        exit 1
      fi
    fi
    # A cluster that is being built may have this Application before the definitions of the provider.
    for resource in "$@"; do
      until kubectl --namespace "$place" get "$resource" --ignore-not-found >/dev/null; do
        sleep 5 # the deadline of the job ends this, and Argo CD begins again
      done
    done
    ;;
  made)
    # With its finalizer, none goes before the provider has seen that the cloud has nothing.
    for resource in "$@"; do
      until kubectl --namespace "$place" get "$resource" --ignore-not-found --output 'jsonpath={.metadata.finalizers}' | grep -q '"finalizer.managedresource.crossplane.io"'; do
        sleep 2 # the deadline of the job ends this
      done
    done
    [ -n "$had" ] || kubectl create configmap "a2p-$CAPACITY" --from-literal=kind="$KIND" --from-literal=name="$NAME" --from-literal=owner="$OWNER" --from-literal=state=made
    ;;
  end)
    case "$had" in
      */made) kubectl patch configmap "a2p-$CAPACITY" --type merge --patch '{"data":{"state":"ended"}}' ;;
      */ended) echo "a2p-$CAPACITY has ended before" ;;
      "") echo "this cluster never had $KIND.$NAME whole: nothing is written down" ;;
    esac
    ;;
esac
