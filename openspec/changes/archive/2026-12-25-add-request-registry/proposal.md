# Proposal

## Why

GitLab is the only memory of a request. Its key, its owner and its history are in the description of a merge
request, which whoever maintains the project can edit, and are found by a search that GitLab limits. A key works as long as
GitLab keeps the merge request. When GitLab fails between the branch and the merge request, the request
stays half done until some agent happens to write to the same Capacity. A lock that serialises writes works in one
process only. And since an agent's name is the owner, no agent can be renamed.

## What Changes

- Each accepted request and each Capacity is a row, owned by an agent's id, written before GitLab is asked for anything.
- That row is the outbox: any server can finish a request that another one left, and none is made twice.
- One call to GitLab every few seconds follows every merge request, instead of a search for each question.
- The file on `main`, the commit and the merge request name the agent's id beside its name.
- `a2p registry import` records what GitLab has and the database lacks: for the upgrade, and after a restore.
- `a2p agent update --name`.

## Capabilities

### New Capabilities

- `request-registry`: what is recorded of a request, its states, its delivery to GitLab and its recovery.

### Modified Capabilities

- `capacity-requests`: locks, keys, replays and completion rest on the registry.
- `agent-access`: ownership by id; the server's account needs no exemption any more.
- `audit-trail`: events of requests.
- `capacity-api`: the answer when GitLab refuses the server after a request was recorded.
- `database`: a server that is not stopped does not hold up a migration.

## Scope

In: the three writes (create, change, release), their recovery, their decision in GitLab, ownership.

Out: observing the provisioning in the background (`add-capacity-observer`: until then an inspection reads the
providers as today); showing the history (`add-capacity-history`); cancelling a request; accepting requests while
GitLab is down.

## Dependencies

`add-agent-registry`.

## Impact

- Code: `internal/store`, `internal/server/write.go` and `read.go`, `internal/capacity/record.go`, `internal/gitlab`.
- `TestOnlyWrites` stays: a branch and a merge request remain the only writes outside the database.
- Decisions: [ADR-0012](../../../docs/explanation/decisions/0012-request-and-audit-data.md) and
  [ADR-0013](../../../docs/explanation/decisions/0013-consistency-and-observation.md).
