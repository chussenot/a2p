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
        text merge_request_url "as in the receipt"
        timestamptz gitlab_updated_at "of the last decision seen"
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
owner never sees the first one's history. The address of the merge request is stored as the first receipt gave it, so that a repeat
is identical even when the project was renamed.

The server's role may insert both kinds of row. It may update neither who made a request, what it asks, its key, nor who owns a Capacity: the
`UPDATE` right is given for the other columns only.

PostgreSQL itself holds the rules that two servers could otherwise break:

| Rule | Unique index |
|---|---|
| One living Capacity per name | `capacity(kind, name) WHERE ended_at IS NULL` |
| One open request per Capacity | `request(capacity_uid) WHERE status IN ('queued', 'submitted')` |
| One request per key | `request(agent_id, key_digest) WHERE status <> 'not_submitted'` |

There is no index on the number of the merge request: a GitLab that was built again counts from 1 in a project that can have the same
id. A merge request is recognised by its source branch, which contains the request's id.

## States of a request

```mermaid
stateDiagram-v2
    [*] --> queued: recorded
    queued --> submitted: merge request exists
    queued --> not_submitted: GitLab refused for good, nothing exists
    submitted --> merged
    submitted --> rejected: closed
    rejected --> submitted: opened again
    rejected --> merged: opened again and merged
    merged --> succeeded: observed
    merged --> failed: observed
    failed --> succeeded: observed
    merged --> superseded: a later one was merged
    failed --> superseded: a later one was merged
```

The words of the goal, and where each is: *received* and *validated* come before the row, since a refusal writes
nothing; *submitting* is `queued` with a lease; *provisioning*, *ready*, *released*, *unknown* are phases of the
Capacity, not of a request; *partially applied* is the reason of `failed`. The transitions marked *observed* come with
`add-capacity-observer`; until then a request stops at `merged` or `superseded`.

## Accepting a request

1. Authentication, negotiation, body, key, as today.
2. Look up the agent and the key's digest, SHA-256 of the agent's id and the key. Found, with another fingerprint: 409. With a merge request: its receipt.
   `queued`: go to step 6 with that row, once no other attempt has its lease.
3. Policy and parameters.
4. Read from the database the latest request of the living Capacity of that name, whoever owns it. Then read from GitLab the Capacity's file on `main` and, for a creation, from the provider what is left under the name.
   When that request is open, nothing is read: step 5 refuses, whatever GitLab says of the file.
   GitLab or Kubernetes not answering: 503 `upstream_unavailable`, nothing recorded, the key is not used up.
5. One transaction, with an advisory lock on the agent: step 2 is made again, for a second call with the same key that came meanwhile; the agent is still active and its policy version the same; the
   open requests are counted; the living Capacity is found or made; the request is inserted as `queued`, leased to
   this server; event `request.accepted`. The former row of a name is ended here when its latest request is still the one
   that step 4 read first, in the same state, that state was neither `queued` nor `submitted`, and the evidence read after it says the name is free. When that request changed meanwhile,
   steps 4 and 5 run again: the evidence may be older than a merge. A row is ended because a release was merged, or the owner took the file off `main` by hand.
6. Deliver (below), within the time left of the 45 seconds.
7. The receipt, or 503 `outcome_unknown` while it is still `queued`: "Recorded. Repeat it with the same key for the receipt."

Nothing after step 5 depends on the agent: the request is delivered even if it never comes back.

A refusal that rests on a stored state (`change_in_progress`, `too_many_changes`, `name_unavailable` for an open creation) is
checked first: the open merge requests it counted are read once from GitLab, by their branch and only when it has none by their number, their decisions are recorded, and steps 4 and 5 run
again. So an agent never waits for the follower to see a merge it already knows of.

When a connection fails during the commit of step 5, the row may or may not exist: 503 `outcome_unknown`, and the
same key finds out.

## Delivering a request

The row is the outbox. Whoever delivers takes a lease: an `UPDATE` that sets `lease_until` to 60 seconds ahead where it is past or null and
returns `attempts + 1`. A server takes only rows with the `project_id` of its own configuration, here and when it follows, and those that have none (a release by an administrator, who has no
configuration), to which it gives its own with the lease. All the work of a lease has a deadline of 45 seconds, so a slow server is done before another
starts; every later write to the row requires the same `attempts`, so one that was paused cannot overwrite its successor.

```mermaid
sequenceDiagram
    participant W as any server
    participant D as database
    participant G as GitLab
    W->>D: lease a queued request
    W->>G: create commit on a2p/<kind>/<name>/<request id>
    Note over W,G: from the second attempt on, first look for the merge request<br/>by its branch, in any state, then for the commit on main. Found: record it and its state, done.
    alt created
        W->>D: branch, commit
    else 400: exists, or cannot be made
        W->>G: compare main with the branch
        Note over W,G: exactly our commit: go on.<br/>no branch: refused.<br/>anything else: altered
    end
    W->>G: create the merge request (409: look for it by its branch)
    W->>D: number, address, submitted, event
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
| The same, and the owner merged it meanwhile, which deletes the branch | finds it, `merged`, and records both |

- GitLab not answering, a 5xx, 401 or 403: stays `queued`; next attempt after 5, 10, 20, 40, then 60 seconds, without a limit, since
  each has a cure that is not a new request. `last_error` and an event when its class changes.
- 409 and no merge request of the server's own account: somebody opened one by hand on this branch. Tried again like the former, and the log names it. Once it is
  closed the server makes its own; once it is merged, `main` has the commit (next section).
- A 404, or any other answer that is neither a success nor listed here: tried again like the former.
- The commit refused and no branch, no merge request: the file on `main` is not what step 4 saw (somebody changed it). `not_submitted`, reason
  `main_changed`. During the first delivery the checks run once more and their outcome is the answer.
- The merge request refused with 400 five times, over at least five minutes: `not_submitted`, reason `gitlab_refused`. The branch
  stays: the server may not delete it, and its name is never used again.
- "Exactly our commit" is: one commit, with the trailer `A2P-Request-Id` of this request, that changes the one file to the content the request gives. The agent's
  name is not compared, since it can change.
- A branch that has anything else than the commit: `not_submitted`, reason `branch_altered`, and an error in the log.
- From the second attempt on, when an agent made the request, is no longer active, and neither branch nor merge request exists: `not_submitted`,
  reason `agent_inactive`. An administrator's request is not concerned. What reached GitLab stays there for the owner to decide.

`not_submitted` frees the key and the Capacity, and ends the Capacity when the request was its creation: a repeat is evaluated as a new request, as after any refusal. A repeat of a
request that ended so during the call of the agent gets 502 `upstream_refused`.

Two merge requests for one branch remain possible: GitLab can still be working on a creation whose answer did not come in 10 seconds when
the next attempt finds nothing. They have the same commit. The rule stays that of today: the merged one counts, else the open one, else the one with
the lower number. Whoever meets a merge request with another number than the recorded one reads all those of the branch and applies it.

## `main` is the last word

A request may be on `main` although its merge request cannot be found: GitLab was built again from a bundle, or somebody merged the branch another way.
GitLab can accept a commit that changes nothing, and a second attempt would then open an empty merge request for a change that is on `main` already.
So before a second attempt writes, and before a request gets one of the outcomes `main_changed`, `agent_inactive`, `branch_altered`, `gitlab_refused` or `merge_request_gone`, the commits of `main` that touch the Capacity's file are
read. One with the trailer `A2P-Request-Id` of the request: it is `merged`, with that commit, without a number if none is known, and its Capacity lives.

Whoever may push a branch can write that trailer. So the commit must be the one that the server made, or have come with a merge request of the request's branch, whoever
opened it, or with none at all: somebody pushed it to `main`, which only who administers the project can, or filled GitLab from a copy. One that came with a merge request of
another branch does not count. A branch that is merged by hand is therefore one that is merged as it is; its commit picked into another branch, whose merge request is then merged, is not the request.

## Following the decisions

Every 5 seconds, each server asks GitLab once for the merge requests of its account that were updated since the last
time (`author_username`, `updated_after`, `order_by=updated_at`, `sort=asc`, `state=all`, 100 at most). The table `follower` has, per project, the time
to ask from. There is no lease: recording a decision twice changes nothing, and the time only moves forward (`greatest`), in the transaction
that records the decisions. It is GitLab's own time: that of the last row less one minute of overlap, since GitLab can show a change after one that it dates later. It is never later than
a minute ago, so that a clock of GitLab that was ahead for a while does not carry it along. When the page was full, the next one is asked for at once, from the time of the last row; that time stays in the server's
memory. When the whole page has one and the same time, the following page of the same time is asked for.
Before the first call it is that of the oldest request that is not decided, less one hour, or an hour ago when there is none: it is by the clock of the database, and that of GitLab can be behind. A decision made before the first call is missed when it is more than an hour behind; `a2p registry import` finds it. The import sets it to before its first read. Tried on 19.7.0: a merge, a close and a
reopening are in the next answer.

GitLab writes who decided, and when, in a transaction after the one that changes the state. A row that is merged or closed and has no time of it ends the page, once: the next round takes it as it is.

When a branch has several merge requests, the rule of the delivery applies: the merged one, else the open one, else the lowest number. So those of the branch are read, one call, for a row that is closed, and for
an open one with another number than the recorded one; nothing more is read for a merged row. `gitlab_updated_at` is then the latest update of them all: the one that counts can have been updated before another one that counted until now.

| Seen | Recorded |
|---|---|
| older than `gitlab_updated_at` of the request | nothing: a server that was paused cannot bring back a former state |
| merged | `merged`, by whom, when, the commit; earlier `merged` or `failed` requests of the Capacity become `superseded` |
| closed | `rejected`, by whom, when; a creation ends its Capacity |
| open, was `rejected` | `submitted` again; the Capacity lives again. If the name was given to another meanwhile, or another request is open: an event `request.conflict` and an error in the log, and nothing else changes |
| merged, was `rejected` | first as the line above, then as `merged`. In the conflict: `merged` and the event, and the owner of the name does not change |
| a creation opened again, or merged, and the last thing merged for the living Capacity of the name is its release | that Capacity ends, and the one of the creation lives, whatever the times say: what was found on `main` without a merge request has the time of its commit only, which can be before merges that came first. Until the next import the name can then be of an agent that the file does not name: nobody can use it |
| a creation merged after the last merge for the living Capacity of the name | the same: GitLab merges a creation only when `main` has no file |
| closed, a creation, and the last request of the name that was merged, of any Capacity, is not a release | as above, and the Capacity of that one lives again: its file can be on `main`. The same when the newer creation is `not_submitted` |
| the branch of a `queued` request | its number and state, as the delivery would |
| a merge request that GitLab cannot tell more about | nothing of it, nor of what comes after for the same Capacity. The rest of the page is recorded, unless GitLab fails three times, and the next round begins before it. So one that fails for long holds up what comes after 100 updates, and three hold up all that comes after them: the log says it at each round |
| a request the database does not have | an error in the log that names `a2p registry import`, once for each time it was updated |

Whoever reads the merge request of a `submitted` request by its number (a refusal, later the observer) and gets a 404, or one with another
branch, while the project itself answers, records `rejected` with the reason `merge_request_gone`: an administrator deleted it, or GitLab was built again.

## Ownership

The database says who owns a Capacity: `capacity.agent_id`, set when the row is made and never from GitLab. Every query of the store on
behalf of an agent has the agent's id as an argument and a condition on it.

The file on `main` holds the agent's id as `owner`, and so do the annotations of the resources, where they held the name. A file
written before has the name until its next change. Both are for people and for recovery. A file on `main` that no living row of the
database knows is nobody's: its name is `name_unavailable`, and to inspect it is `not_found`.

A file with the id of another agent than the owner is not that of the Capacity: whatever went wrong before, nobody changes or releases what is somebody else's. For the owner the
Capacity is `not_found`, and the log names the file, until the file has the owner's id again. While the creation is still open, the file is as if it was not there. A name instead of an id
is accepted: it is from before the registry, and can have changed.

The commit has the trailers `A2P-Agent` (name), `A2P-Agent-Id`, `A2P-Request-Id`, `A2P-Capacity`, `A2P-Action`, and as today the digests `A2P-Request` and `A2P-Fingerprint`, from which the import recovers the keys. The author stays the name, with `<id>@a2p.invalid` as address.

## Import and recovery after a restore

This is the one place where ownership is read from Git, by an administrator, for what the database does not have.

`a2p registry import --config FILE` reads the merge requests of the server's account and the files on `main`, and prints what the database
lacks. With `--apply` it first brings the requests it has up to date, by the rules of the delivery and the follower (numbers of `queued` ones, decisions, ends
of Capacities; those of another `project_id` that are open, or have their merge request in the configured project, move to that one), since a later request may only exist because an earlier one ended. Then it adds the others in the order in which their merge requests were made. All in one transaction, as an administrator: Capacities, requests with their state in GitLab, and an event
`capacity.imported` or `request.imported` each, of the category `administration`, which the server's role cannot write. Running it again finds nothing.

GitLab is read before the transaction, which locks the tables `capacity`, `request` and `follower`: a server that runs waits, and what it recorded meanwhile is found by its id. A connection of `a2p_server` that
keeps the import from this lock for 0.4 seconds is ended (PostgreSQL looks for a deadlock after one, and ends whoever notices it), for which `roles.sql` makes `a2p_admin` a member of `a2p_server`: whoever has the server's password must not be able to hold up an administrator. For the same reason
the database accepts no value from the server's role that a reader could not take, such as the time `infinity`. Without `--apply` the
same transaction is taken back. What is on `main` and in no merge request is known only once these are recorded, so the transaction is made twice, the first time to be taken back.
What cannot be recorded as GitLab has it goes to stderr, each time, and does not stop the others. An error of GitLab or of the database stops all: nothing is recorded, and the command can be run again.

- An agent is found by the id of the record, else by its name. One whose id is unknown (created after the backup) is made again with that
  id and its name, or `recovered-<8 digits of the id>` when the name is taken; `suspended`, owner `unknown`, without profile, policy or credential.
  `reactivate` refuses until `update` gave it a profile and a policy. An unknown name without an id stops the import: `a2p agent create` makes the agent. So does a name that another agent had before, which the events tell, or that a record with another id has, or that only this import made again, whose events are lost: the record can be of either, and `--agent NAME=ID` says of whom, also an agent that only the records know. a2p does not guess: a wrong guess gives somebody's Capacity away.
- A record is taken only from a merge request of the server's own account into `main`, whose branch is the one of the record, whose commit has the same record and which has no commit with another one. The name of the agent can differ when its id is the same. The parameters must be those of the kind, without its limits.
- A request that a server delivered after GitLab was read is left as it is.
- A record without an id, from before the registry, gets one from its key: `req-` and the first 32 digits of its digest, so that a second import knows it.
- The database's word stands: a request that has the place of a Capacity now keeps it when it is later than the one from GitLab, by when their merge requests were made. That one is then recorded on a Capacity that has ended, and, if it is
  open, as `rejected` with the reason `name_unavailable` or `change_in_progress`. When the one from GitLab is later, an earlier one that is open has been opened again since, and is recorded so. Once the place is free, the next update of
  the merge request, or the next import, opens it again (as in "Following the decisions").
- A Capacity whose file is on `main` and that no merge request explains (GitLab was filled from a bundle) is taken from the commits of that file: the last one with
  a record gives the owner and the request, `merged`, without a number. A commit that came with a merge request of another account does not count: its author chose the message. One that came with a merge request of the server counts when that has its record in the description too, or
  else when the file on `main`, which the owner merged, names the same agent, and never when another commit of it has another record: who may push to the branch can add one, or put it in the place of the server's. One
  that was pushed to `main` does: only who administers the project can. Without such a commit the file stays nobody's, and the output names it.
- A file on `main` whose Capacity has ended in the database (the owner put it back, or GitLab was filled after the servers had seen it empty): the last commit of the file with a
  record names the request. Its Capacity lives again with the owner recorded in the database, unless the name has a living owner, which the output names. A living one that was released ends; an event `capacity.imported`.
  The same when the file names another agent than the living owner: `main` has the last word over any order of times, since people can merge a branch by hand, in any order and without a merge request. Both must agree on it, the
  owner in the file and the record of the commit that brought it; else nobody gets it, and the output says so. A file from before the registry has a name only, which another agent can have by now. Such a name is believed when the last commit is from before the registry too, and never against a record with an id: the import then changes nothing. The server accepts a file with a name for the living owner in the registry, whatever the name: the import names the file when it is not the present name of that owner. So it does when the file cannot be read, and when the living owner has an open request: the first import after it is closed corrects the owner. A name that changed hands while the import read GitLab is named, and left to the next one. This costs one call for each file.
- The digests are taken over, so a key used after the backup, or before the upgrade, still gets its receipt. Before this change the digest was made with the agent's name
  instead of its id: step 2 looks for both, so those older keys work as long as the agent keeps its name. A request without a number has no receipt: its repeat is `outcome_unknown`,
  never a second change.

After a restore, before a server starts: (1) **review rights**, since a token revoked, an agent suspended or a limit lowered after the backup is valid again; `restore`
prints each agent with its state, its credentials and the date of its policy, and the former database, when it still exists, has the later events; (2) when GitLab was built again too, fill it from its own
backup, not from GitHub; (3) import; (4) start. A server started before says so in its log for each request it does not know.

## Several servers

Any number may run on one database. They share the rules above; nothing is per process. The lock `writing` disappears.

## Security

The exemption from GitLab's limit on searches is no longer needed; the setup stops adding it and removes it for the accounts it made. The
token's permissions stay. The description of a merge request is no longer read, except by the import.

## Migration

Tables only. A server that is not stopped does not hold up `migrate`: a connection of its role that keeps a lock for 0.4 seconds is ended, as for the import. Stop the servers, back up, migrate, `a2p registry import --apply`, start. Going back: the former binary reads GitLab as before, but
does not know the branches that carry an id: requests made since are invisible to it. The backup and this limit are in the upgrade notes.

## Non-functional

- A write needs at most 6 calls to GitLab when nothing fails, and no search.
- 20 requests at once from two agents to two servers for one name: one is accepted.
- A request left by a dead server is delivered within 75 seconds of its lease, once GitLab answers.
- The refusal `change_in_progress` for a request without a merge request says: "A request for this Capacity is being submitted."

## Tests

Unit and store tests per scenario. An end-to-end run has its own database (`add-database`), dropped at its end, besides its own project. The interruptions are tested on a fake GitLab at each row of the table, and end to end through a relay in front of
the real GitLab (`scripts/e2e.py`) that can lose an answer or kill the server at a chosen call. The relay changes nothing of what
GitLab does.

## Documentation

ADR-0012, ADR-0013; ADR-0007 marked as partly superseded; `request-capacity.md`; `capacity-api.md` (repeating a request);
`run-the-server.md` (several servers, upgrade, a request that stays queued); `run-the-database.md` (after a restore).
