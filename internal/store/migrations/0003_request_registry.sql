CREATE TABLE capacity (
  uid        text PRIMARY KEY,
  kind       text NOT NULL,
  name       text NOT NULL,
  agent_id   text NOT NULL REFERENCES agent,
  created_at timestamptz NOT NULL DEFAULT now(),
  ended_at   timestamptz CHECK (isfinite(ended_at)),
  UNIQUE (uid, agent_id)
);
CREATE UNIQUE INDEX capacity_living ON capacity (kind, name) WHERE ended_at IS NULL;
CREATE INDEX capacity_name ON capacity (kind, name);

CREATE TABLE request (
  id                  text PRIMARY KEY,
  capacity_uid        text NOT NULL,
  agent_id            text NOT NULL,
  actor_type          text NOT NULL DEFAULT 'agent' CHECK (actor_type IN ('agent', 'administrator', 'import')),
  actor_id            text NOT NULL,
  action              text NOT NULL CHECK (action IN ('create', 'change', 'release')),
  parameters          jsonb,
  previous_parameters jsonb,
  policy_version      integer,
  correlation_id      text,
  key_digest          bytea CHECK (length(key_digest) = 32),
  fingerprint         bytea CHECK (length(fingerprint) = 32),
  status              text NOT NULL CHECK (status IN
    ('queued', 'submitted', 'rejected', 'not_submitted', 'merged', 'succeeded', 'failed', 'superseded')),
  reason              text,
  project_id          bigint,
  branch              text NOT NULL,
  commit_sha          text,
  merge_request       integer,
  merge_request_url   text,
  gitlab_updated_at   timestamptz,
  submitted_at        timestamptz,
  decided_at          timestamptz,
  decided_by          text,
  merged_sha          text,
  pipeline_id         bigint,
  pipeline_url        text,
  -- One more must be an integer still, or one row would stop the lease of any.
  attempts            integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 1000000000),
  refusals            integer NOT NULL DEFAULT 0 CHECK (refusals BETWEEN 0 AND 1000000000),
  refused_since       timestamptz,
  next_attempt_at     timestamptz,
  lease_until         timestamptz,
  last_error          text,
  -- The clock: the transaction may have waited for the request before this one.
  created_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
  -- A request belongs to the owner of its Capacity, also when an administrator makes it.
  FOREIGN KEY (capacity_uid, agent_id) REFERENCES capacity (uid, agent_id),
  FOREIGN KEY (agent_id, policy_version) REFERENCES policy,
  CHECK (actor_type <> 'agent' OR actor_id = agent_id),
  CHECK ((action = 'release') = (parameters IS NULL)),
  CHECK (status <> 'submitted' OR merge_request IS NOT NULL),
  -- What the server writes must not stop whoever reads it: a time is not infinity, and parameters
  -- are texts and whole numbers.
  CHECK (isfinite(gitlab_updated_at) AND isfinite(submitted_at) AND isfinite(decided_at) AND isfinite(refused_since) AND
         isfinite(next_attempt_at) AND isfinite(lease_until) AND isfinite(updated_at)),
  CHECK (parameters::text ~ '^\{("[a-z0-9_]+": ("([^"\\]|\\.)*"|-?[0-9]{1,18})(, )?)*\}$'),
  CHECK (previous_parameters::text ~ '^\{("[a-z0-9_]+": ("([^"\\]|\\.)*"|-?[0-9]{1,18})(, )?)*\}$')
);
-- These three hold between servers. The code only says in words what they refuse.
CREATE UNIQUE INDEX request_open ON request (capacity_uid) WHERE status IN ('queued', 'submitted');
CREATE UNIQUE INDEX request_key ON request (agent_id, key_digest) WHERE status <> 'not_submitted';
CREATE INDEX request_capacity ON request (capacity_uid);
-- Not unique: a GitLab that was built again can give a former branch once more.
CREATE INDEX request_branch ON request (branch);

-- From when each project's merge requests are still to be read, in GitLab's time.
CREATE TABLE follower (
  project_id bigint PRIMARY KEY,
  since      timestamptz NOT NULL CHECK (isfinite(since))
);

ALTER TABLE event
  ADD FOREIGN KEY (capacity_uid) REFERENCES capacity,
  ADD FOREIGN KEY (request_id) REFERENCES request,
  -- A later migration that adds a type replaces this list.
  ADD CONSTRAINT event_type CHECK (category = 'administration' OR (category, type) IN (
    ('intent', 'request.accepted'),
    ('gitlab_write', 'request.branch_created'), ('gitlab_write', 'request.submitted'), ('gitlab_write', 'request.delivery_failed'),
    ('gitlab_observation', 'request.merged'), ('gitlab_observation', 'request.rejected'),
    ('gitlab_observation', 'request.reopened'), ('gitlab_observation', 'request.conflict'),
    ('lifecycle', 'request.not_submitted'), ('lifecycle', 'request.superseded'),
    ('lifecycle', 'capacity.ended'), ('lifecycle', 'capacity.revived')));

GRANT SELECT ON capacity, request, follower TO a2p_server;
-- Not when, nor that somebody else than the agent asks. By column also because a right to the whole
-- table is one to lock it.
GRANT INSERT (uid, kind, name, agent_id) ON capacity TO a2p_server;
GRANT INSERT (id, capacity_uid, agent_id, actor_id, action, parameters, previous_parameters, policy_version, correlation_id,
  key_digest, fingerprint, status, project_id, branch, attempts, lease_until) ON request TO a2p_server;
GRANT INSERT (project_id, since) ON follower TO a2p_server;
GRANT UPDATE (ended_at) ON capacity TO a2p_server;
GRANT UPDATE (since) ON follower TO a2p_server;
-- Not who made a request, what it asks, its key nor its branch.
GRANT UPDATE (status, reason, project_id, commit_sha, merge_request, merge_request_url, gitlab_updated_at, submitted_at,
  decided_at, decided_by, merged_sha, pipeline_id, pipeline_url, attempts, refusals, refused_since, next_attempt_at,
  lease_until, last_error, updated_at) ON request TO a2p_server;
