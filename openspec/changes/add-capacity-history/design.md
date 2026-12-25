# Design

## For an agent

`GET /capacities/{id}/history?limit=<1 to 100, 50 when absent>&before=<event id>`, with the headers of every operation:

```json
{"ucp": {"...": "..."},
 "history": {
   "id": "namespace.team-a",
   "requests": [{"id": "req-...", "action": "create", "status": "succeeded", "requested_at": "...",
     "requested_by": "agent", "parameters": {}, "previous_parameters": {}, "policy_version": 3, "correlation_id": "...",
     "change": {"number": 7, "url": "...", "submitted_at": "...", "decided_at": "..."},
     "execution": {"pipeline": 12, "url": "..."}}],
   "events": [{"id": 101, "at": "...", "type": "capacity.phase_changed", "source": "argocd", "request": "req-...",
     "from": "provisioning", "to": "ready", "reason": "available"}],
   "next": 57}}
```

- All Capacities the agent has had under that id, newest first; those of another agent under the same name do not appear. That the
  name was taken can be seen, as from `name_unavailable` (`capacity.ended` with the reason `name_free` or `place_taken`), but not by whom. No own Capacity: the outcome `not_found`, as for an inspection.
- The latest 100 requests, and the events page by page; `next` is absent on the last page.
- Events of administration and the GitLab users who decided are left out: they are not about the agent's own acts. `requested_by` is
  `agent` or `administrator`; what was imported is the agent's.

- What is empty is absent: a request has a `reason` when it ended without success, `parameters` unless it is a release, `change` once it has a
  merge request. An event that records a difference has the `conditions` and `resources` that differ, as an inspection shows them.
- `limit` or `before` out of range is `invalid_request`, 400.

The operation is an addition: a client that validates the existing answers sees no difference, so the capability keeps its version.

## For an administrator

| Command | Shows or does |
|---|---|
| `a2p capacity list [--agent A] [--all]` | id, owner, phase, age of the observation, open request; `--all` with those that ended |
| `a2p capacity show ID` | every Capacity that had this id: owner, requests with policy version, merge request, commit, who decided, pipeline; then the events |
| `a2p capacity release ID` | records a release; a running server delivers it as a merge request |
| `a2p audit [--agent A] [--capacity ID] [--request R] [--type T] [--since TIME] [--limit N]` | events, newest last, 100 unless told otherwise |

Tables for people, `--json` (one object per line) for programs. The same connection and identity as `a2p agent`.

**Release by an administrator.** The request has `actor_type` `administrator` and the login's name, the owner's `agent_id`, no `project_id` (the server that delivers it sets its own), no key, and does not count
towards the agent's limit. It is refused while the database has an open request: the command has no access to GitLab, so it does not check a stored state there, and says so. The merge request says that an administrator asks. It goes through the
same outbox and the same review, also when the agent is revoked. The record and a trailer `A2P-Administrator` name the administrator, by which the import knows such a request, and why its record is valid without digests;
the commit's author is that name, with `<login>@administrator.a2p.invalid` as address: an administrator of a2p has no way around Git either. If the file is not on `main`, or has the id of
another agent, it ends as `not_submitted`, `main_changed`. A file that cannot be read is let through: this is how a broken one is removed, and whoever merges sees whose it was.

The login must have letters, digits, `_`, `.` and `-` only, as it becomes the author of a commit and a trailer: another one is told so. The command
waits a second for a lock that a connection of the server's role has on the Capacity, then ends that connection, as the import does. An import
records such a release as the administrator's whom its record names.

`a2p capacity show --json` has the document of the policy beside its version. An argument that matches nothing gives an empty list, except for `show`.

Reading is not recorded as an event: PostgreSQL's log can do it (`log_statement`), and the documentation says how.

## Who sees what

| | Its own | Others' | Events of administration |
|---|---|---|---|
| Agent, over HTTP | yes | no | no |
| Administrator, by the command line | yes | yes | yes |
| Server's role | reads, for the above | | |

## Failure

Reads only, and one insert. Without the database: 503, or exit 1.

## Migration

Two indexes: `event(capacity_uid, id)`, `event(agent_id, id)`.

## The proof of the whole

`scripts/e2e.sh all` runs every scenario on one platform. `scripts/e2e.sh attribution` makes two agents create, change and release one Capacity of each
mechanism, then answers the eleven questions of the goal from `a2p capacity show --json` alone, after a restart, and again from a restored backup.

## Documentation

`explanation/control-plane.md` (architecture, the five notions, security model), `how-to/read-the-history.md`, `how-to/recover.md` (GitLab, database, credentials,
cluster), `reference/capacity-api.md`, `reference/cli.md`, `README.md`.
