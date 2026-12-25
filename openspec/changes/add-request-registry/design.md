# Design

## Data

```mermaid
erDiagram
    agent ||--o{ capacity : owns
    capacity ||--|{ request : "is changed by"
    agent ||--o{ request : makes
    capacity ||--o{ event : has
    request ||--o{ event : has
    capacity {
        text uid PK "cap-<32 hex>"
        text kind
        text name
        text agent_id FK "the owner"
        timestamptz created_at
        timestamptz ended_at "null while it lives"
    }
    request {
        text id PK "req-<32 hex>"
        text capacity_uid FK
        text agent_id FK
        text actor_type "agent, administrator, import"
        text actor_id
        text action
        jsonb parameters
        jsonb previous_parameters
        int policy_version
        text correlation_id
        bytea key_digest
        bytea fingerprint
        text status
        text reason
        bigint project_id
        text branch
        text commit_sha
        int merge_request
        timestamptz submitted_at
        timestamptz decided_at
        text decided_by "GitLab user name"
        text merged_sha
        bigint pipeline_id
        text pipeline_url
        int attempts
        int refusals
        timestamptz next_attempt_at
        timestamptz lease_until
        text last_error
        timestamptz created_at
        timestamptz updated_at
    }
```

A name can live again after a release, with another owner, so the row has a `uid` of its own: the second
owner never sees the first one's history. The address of a merge request or a pipeline is made from GitLab's
address, the project and the number, except the pipeline's, which GitLab gives.

PostgreSQL itself holds the rules that two servers could otherwise break:

| Rule | Unique index |
|---|---|
| One living Capacity per name | `capacity(kind, name) WHERE ended_at IS NULL` |
| One open request per Capacity | `request(capacity_uid) WHERE status IN ('queued', 'submitted')` |
| One request per key | `request(agent_id, key_digest) WHERE status <> 'not_submitted'` |
| One row per merge request | `request(project_id, merge_request)` |

## States of a request

```mermaid
stateDiagram-v2
    [*] --> queued: recorded
    queued --> submitted: merge request exists
    queued --> not_submitted: GitLab refused for good, nothing exists
    submitted --> merged
    submitted --> rejected: closed
    rejected --> submitted: opened again
    merged --> succeeded: observed
    merged --> failed: observed
    failed --> succeeded: observed
    merged --> superseded: a later one was merged
    failed --> superseded: a later one was merged
```

The words of the goal, and where each is: *received* and *validated* come before the row, since a refusal writes
nothing; *submitting* is `queued` with a lease; *provisioning*, *ready*, *released*, *unknown* are phases of the
Capacity, not of a request; *partially applied* is the reason of `failed`. The last three transitions come with
`add-capacity-observer`; until then a request stops at `merged`.

## Accepting a request

1. Authentication, negotiation, body, key, as today.
2. Look up the agent and the key's digest, SHA-256 of the agent's id and the key. Found, with another fingerprint: 409. With a merge request: its receipt.
   `queued`: go to step 6 with that row.
3. Policy and parameters.
4. Read from GitLab the Capacity's file on `main` and, for a creation, from the provider what is left under the name.
   GitLab or Kubernetes not answering: 503 `upstream_unavailable`, nothing recorded, the key is not used up.
5. One transaction, with an advisory lock on the agent: the agent is still active and its policy version the same; the
   open requests are counted; the living Capacity is found or made; the request is inserted as `queued`, leased to
   this server; event `request.accepted`. The former row of a creation is ended here when its release was merged and the
   evidence of step 4 says the name is free.
6. Deliver (below), within the time left of the 45 seconds.
7. The receipt, or 503 `outcome_unknown` while it is still `queued`: "Recorded. Repeat it with the same key for the receipt."

Nothing after step 5 depends on the agent: the request is delivered even if it never comes back.

A refusal that rests on a stored state (`change_in_progress`, `too_many_changes`, `name_unavailable` for an open creation) is
checked first: the open merge requests it counted are read once from GitLab, their decisions are recorded, and step 5 runs
again. So an agent never waits for the follower to see a merge it already knows of.

When a connection fails during the commit of step 5, the row may or may not exist: 503 `outcome_unknown`, and the
same key finds out.

## Delivering a request

The row is the outbox. Whoever delivers takes a lease: an `UPDATE` that sets `lease_until` to 60 seconds ahead where it is past or null and
returns `attempts + 1`. All the work of a lease has a deadline of 45 seconds, so a slow server is done before another
starts; every later write to the row requires the same `attempts`, so one that was paused cannot overwrite its successor.

```mermaid
sequenceDiagram
    participant W as any server
    participant D as database
    participant G as GitLab
    W->>D: lease a queued request
    W->>G: create commit on a2p/<kind>/<name>/<request id>
    alt created
        W->>D: branch, commit
    else 400: exists, or cannot be made
        W->>G: compare main with the branch
        Note over W,G: exactly our commit: go on.<br/>no branch: refused.<br/>anything else: altered
    end
    W->>G: merge request of that branch? (from the second attempt on)
    W->>G: else create it
    W->>D: number, submitted, event
```

The branch has the request's id, so GitLab makes it at most once and nobody can take its name in advance. Trying again after any
interruption, at any point, arrives at the same branch and the same merge request:

| Interrupted | Next attempt |
|---|---|
| Before the commit | makes it |
| After the commit, answer lost | 400, finds its own commit, goes on |
| Before the merge request | makes it |
| After the merge request, answer lost | finds it by its branch |
| Before the last write to the database | finds it by its branch |

- GitLab not answering, a 5xx, 401 or 403: stays `queued`; next attempt after 5, 10, 20, 40, then 60 seconds, without a limit, since
  each has a cure that is not a new request. `last_error` and an event when its class changes.
- The commit refused and no branch: the file on `main` is not what step 4 saw (somebody changed it). `not_submitted`, reason
  `main_changed`. During the first delivery the checks run once more and their outcome is the answer.
- The merge request refused with 400 five times, over at least five minutes: `not_submitted`, reason `gitlab_refused`. The branch
  stays: the server may not delete it, and its name is never used again.
- A branch that has anything else than the commit: `not_submitted`, reason `branch_altered`, and an error in the log.
- From the second attempt on, when the agent is no longer active and its branch does not exist: `not_submitted`, reason
  `agent_inactive`. What reached GitLab stays there for the owner to decide.

`not_submitted` frees the key and the Capacity, and ends the Capacity when the request was its creation: a repeat is evaluated as a new request, as after any refusal. A repeat of a
request that ended so during the call of the agent gets 502 `upstream_refused`.

Two merge requests for one branch need two servers inside one lease, which the deadline excludes; when it happened nevertheless
(a process suspended for a minute at that point), the one with the lower number counts, as today.

## Following the decisions

Every 5 seconds, one server among all asks GitLab once for the merge requests of the server's account that were updated since the last
time (`author_username`, `updated_after`, `order_by=updated_at`, `state=all`), whatever their number. The table `follower` has one row with the time
to ask from and a lease of 60 seconds; the time is GitLab's own, less one minute of overlap. Tried on 19.7.0: a merge, a close and a
reopening are in the next answer.

| Seen | Recorded |
|---|---|
| merged | `merged`, by whom, when, the commit; earlier `merged` or `failed` requests of the Capacity become `superseded` |
| closed | `rejected`, by whom, when; a creation ends its Capacity |
| open, was `rejected` | `submitted` again; the Capacity lives again. If the name was given to another meanwhile, or another request is open: an event `request.conflict` and an error in the log, and nothing else changes |
| a request the database does not have | an error in the log that names `a2p registry import` |

## Ownership

The database says who owns a Capacity: `capacity.agent_id`, set when the row is made and never from GitLab. Every query of the store on
behalf of an agent has the agent's id as an argument and a condition on it.

The file on `main` holds the agent's id as `owner`, and so do the annotations of the resources, where they held the name. A file
written before has the name until its next change. Both are for people and for recovery. A file on `main` that no living row of the
database knows is nobody's: its name is `name_unavailable`, and to inspect it is `not_found`.

The commit has the trailers `A2P-Agent` (name), `A2P-Agent-Id`, `A2P-Request-Id`, `A2P-Capacity`, `A2P-Action`; the digests leave
them. The author stays the name, with `<id>@a2p.invalid` as address.

## Import and recovery after a restore

`a2p registry import --config FILE` reads the merge requests of the server's account and the files on `main`, and prints what the database
lacks. With `--apply` it records it, in one transaction, as an administrator: Capacities, requests with their state in GitLab, and an event
`capacity.imported` or `request.imported` each. Running it again finds nothing.

- An agent is found by the id of the record, else by its name. One whose id is unknown (created after the backup) is made again with that
  id, `suspended` and without a credential, for an administrator to look at. An unknown name stops the import.
- A record is taken only from a merge request of the server's own account whose commit has the same record.
- Keys of requests older than this change are not taken over: a repeat of one is refused by the rules above, not answered with
  its old receipt.

After a restore: import, then start the servers. A server started before says so in its log for each request it does not know.

## Several servers

Any number may run on one database. They share the rules above; nothing is per process. The lock `writing` disappears.

## Security

The exemption from GitLab's limit on searches is no longer needed; the setup stops adding it and removes it for the accounts it made. The
token's permissions stay. The description of a merge request is no longer read, except by the import.

## Migration

Tables only. Stop the servers, back up, migrate, `a2p registry import --apply`, start. Going back: the former binary reads GitLab as before, but
does not know the branches that carry an id: requests made since are invisible to it. The backup and this limit are in the upgrade notes.

## Non-functional

- A write needs at most 6 calls to GitLab when nothing fails, and no search.
- 20 requests at once from two agents to two servers for one name: one is accepted.
- A request left by a dead server is delivered within 75 seconds of its lease, once GitLab answers.

## Tests

Unit and store tests per scenario. The interruptions are tested on a fake GitLab at each row of the table, and end to end through a relay in front of
the real GitLab (`scripts/e2e.py`) that can lose an answer or kill the server at a chosen call. The relay changes nothing of what
GitLab does.

## Documentation

ADR-0012, ADR-0013; ADR-0007 marked as partly superseded; `request-capacity.md`; `capacity-api.md` (repeating a request);
`run-the-server.md` (several servers, upgrade, a request that stays queued); `run-the-database.md` (after a restore).
