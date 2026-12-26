#!/bin/sh
# job.sh ACTION COMMANDS KIND NAME SERVICE_NAMESPACE [NAMESPACE ALIAS ROTATION]: a job of an attachment,
# which templates/attachment.yaml gives to `sh -c`. COMMANDS is the file of the service's kind, as
# files/redis.sh: it is run inside the pod of the service, <KIND>-0.
#   deliver   after a synchronization: gives the user att_NAME of the service a new password and writes it
#             into the Secret a2p-att-ALIAS of a2p-ns-NAMESPACE. Nothing when that Secret has ROTATION and a
#             password that the service accepts; a failure, and nothing altered, when the service does not say
#   end       after the deletion: drops the user
# The password is made here, goes to the service and to the Secret on standard input, and is printed nowhere.
set -eu
action="$1" commands="$2" kind="$3" name="$4" service_namespace="$5"
user="att_$name" host="$kind.$service_namespace.svc"
fail() { echo "attachment $name: $*" >&2; exit 1; }
# service ACTION [HOST]: a command of the kind inside the pod of the service, with this standard input.
service() { kubectl -n "$service_namespace" exec -i "$kind-0" -c "$kind" -- sh -c "$commands" "$kind.sh" "$1" "$user" ${2:+"$2"}; }

case "$action" in
  deliver)
    namespace="a2p-ns-$6" secret="a2p-att-$7" rotation="$8"
    # data TEMPLATE: of the data of the Secret. A Secret that cannot be read is not one without data.
    data() { kubectl -n "$namespace" get secret "$secret" -o go-template="{{with .data}}$1{{end}}" || fail "the Secret $namespace/$secret cannot be read"; }
    delivered="$(data '{{with .rotation}}{{base64decode .}}{{end}} {{with .username}}{{base64decode .}}{{end}}')"
    if [ "$delivered" = "$rotation $user" ]; then
      password="$(data '{{with .password}}{{base64decode .}}{{end}}')"
      # A password that the Secret has and that works is not replaced. One that the service refuses is,
      # as after the service was made again without its users.
      state="$(printf %s "$password" | service login "$host")" ||
        fail "the service did not say whether the delivered password works: nothing was altered"
      case "$state" in
        ok)
          echo "attachment $name: the Secret has the rotation $rotation and a password that works: nothing to do"
          exit 0
          ;;
        refused) echo "attachment $name: the service refuses the delivered password" ;;
        *) fail "the service did not say whether the delivered password works: nothing was altered" ;;
      esac
    fi
    password=""
    for byte in $(od -An -v -N32 -tx1 /dev/urandom); do password="$password$byte"; done
    [ ${#password} = 64 ] || fail "no password could be made"
    printf %s "$password" | service alter >/dev/null || fail "the user $user did not get a new password"
    # Through the Service, as the pods of the agent will: the socket inside the pod proves less.
    state="$(printf %s "$password" | service login "$host")" || state=""
    [ "$state" = ok ] || fail "$host does not accept the new password of $user: the Secret was not written"
    port="$(sh -c "$commands" "$kind.sh" port)"
    url="$(printf %s "$password" | sh -c "$commands" "$kind.sh" url "$user" "$host")"
    # What a kind has besides: nothing for a redis, the database for a postgresql.
    more="$(sh -c "$commands" "$kind.sh" more "$user" "$host")"
    # A kafka has no url: a Secret without one has no such key.
    printf '{"stringData":{"host":"%s","port":"%s","username":"%s","password":"%s",%s"rotation":"%s"%s}}' \
      "$host" "$port" "$user" "$password" "${url:+"\"url\":\"$url\","}" "$rotation" "$more" |
      kubectl -n "$namespace" patch secret "$secret" --type merge --patch-file /dev/stdin >/dev/null ||
      fail "the Secret $namespace/$secret could not be written"
    echo "attachment $name: the rotation $rotation is delivered to the Secret $namespace/$secret"
    ;;
  end)
    service drop </dev/null >/dev/null || fail "the user $user could not be dropped"
    echo "attachment $name: the user $user is dropped"
    ;;
  *) fail "no action $action" ;;
esac
