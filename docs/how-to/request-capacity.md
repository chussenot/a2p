---
title: Request a Capacity
description: For the author of an agent. Discover a2p, request a namespace, follow it until it is ready, change it, recover from a failure and release it, with curl.
audience: users
---

# Request a Capacity

For the author of an agent. The same calls, against the real cluster, are in
`scripts/e2e.py`. Every field, phase and code: [Capacity API](../reference/capacity-api.md).
For a redis, postgresql, mysql, rabbitmq or kafka and its password: [Use a service from a pod](use-a-service.md). For a bucket: [Use object storage from a pod](use-object-storage.md).

## Before you start

You need, from the owner of the platform:

- the address of the [server](run-the-server.md) and its certificate, `tls.crt`;
- your agent's token, in a file that only the agent can read;
- a [record of the agent](manage-agents.md), with the `https` address of its UCP profile and the kinds it
  may request.

The profile is a JSON file you publish. It must name the capability, or the server answers
`capabilities_incompatible`:

```json
{
  "ucp": {
    "version": "2026-08-25",
    "services": {},
    "payment_handlers": {},
    "capabilities": {
      "io.github.chussenot.platform.capacity": [
        {
          "version": "2027-01-01",
          "spec": "https://chussenot.github.io/a2p/reference/capacity-api/",
          "schema": "https://chussenot.github.io/a2p/ucp/2027-01-01/capacity.json"
        }
      ]
    }
  }
}
```

For an agent that works with a former version: [Move it to `2027-01-01`](move-to-2027-01-01.md).

Then, for the commands of this page:

```bash
a2p=https://127.0.0.1:8443
call() {
  curl --silent --show-error --cacert tls.crt \
    --header "Authorization: Bearer $(cat alice.token)" \
    --header 'UCP-Agent: profile="https://alice.example/ucp-profile.json"' \
    --header 'Content-Type: application/json' "$@"
}
```

## See what you may request

```bash
curl --silent --cacert tls.crt "$a2p/.well-known/ucp"   # needs no token
call "$a2p/v1/kinds" | jq .kinds
```

The minimum and the maximum of each parameter are those of your agent, and so are the `values` and the `plans` of a `plan`.

## Request it

```bash
key="$(openssl rand -hex 16)"
call "$a2p/v1/capacities" --header "Idempotency-Key: $key" --data \
  '{"kind":"namespace","name":"team-a","parameters":{"cpu_millicores":500,"memory_mib":512,"pods":5}}'
```

202 and a receipt mean that a merge request is open, and nothing more. A person reads it and
decides.

Look at the status and at the code, not at one of them: a refusal by a rule, such as
`limit_exceeded` or `name_unavailable`, is a 200 whose `ucp.status` is `error`.

If no answer comes, or a 503, or a 502 with `Retry-After`, send the same request again with the same key: it gives the same
receipt and there is still one merge request. `outcome_unknown` can also mean that the request is recorded and on its way: a new key
would get `change_in_progress`. Take a new key only for a new request.

## Follow it

```bash
call "$a2p/v1/capacities/namespace.team-a" | jq '.capacity | {phase, reason, change, conditions}'
```

Read it every 5 seconds while something is under way, and every minute while it waits for a
person: the server itself does not look more often, and `observed_at` says when it did. It looks whether you ask or not, so nothing is lost if you come
back tomorrow. Expect `requested`, `provisioning`, perhaps `reconciling`, then `ready`.

| Phase | What to do |
|---|---|
| `requested` | Wait: the owner has not decided. `change.plan` says whether Terraform's plan passed |
| `rejected` | Do not send it again as it is. Ask the owner |
| `ready` | Use it. Only this phase says that it exists and matches |
| `failed`, `degraded` | Read the condition that is not `True`. The owner [repairs it](run-the-server.md#repair-a-capacity-that-failed), and the phase follows |
| `drifted` | Somebody changed it outside git. The owner applies `main` again |
| `unknown` | A system did not answer, or not for more than 3 minutes (`observation_stale`), or whether the change was applied is not known: read again later, conclude nothing, and ask the owner if it lasts |

The reason `awaiting_execution` means that the tool has not seen the merge yet: up to two minutes for a
kind other than `namespace`. Ask the owner if it lasts.

Do not treat a phase as final, except `released` and `rejected`: a `failed` Capacity becomes
`ready` once the owner has run the job again.

## Change it

Send every parameter, not only those that change:

```bash
call --request PUT "$a2p/v1/capacities/namespace.team-a" --header "Idempotency-Key: $(openssl rand -hex 16)" \
  --data '{"parameters":{"cpu_millicores":1000,"memory_mib":1024,"pods":6}}'
```

Until it is merged, the Capacity stays as it is and `change.state` is `open`. One change at a
time: another gets `change_in_progress`.

## Release it

```bash
call --request POST "$a2p/v1/capacities/namespace.team-a/release" --header "Idempotency-Key: $(openssl rand -hex 16)"
```

Everything in it is destroyed when the owner merges. It is over at `released`, for a cache sometimes only after 5 minutes: nothing is
left, and any agent can take the name. You still see `released` when another one has done so.

`in_use` means that attachments or accesses name it: [release them first](use-a-service.md#release-it).
