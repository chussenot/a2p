-- What was last seen of each Capacity, by whom next, and when. One without an observation, as each
-- that is there already or that is imported, is unknown and due at once, once even when it ended.
ALTER TABLE capacity
  ADD COLUMN phase text DEFAULT 'unknown' CHECK (phase IN ('requested', 'rejected', 'provisioning', 'reconciling', 'ready',
    'degraded', 'drifted', 'failed', 'releasing', 'released', 'unknown')),
  ADD COLUMN reason text DEFAULT 'not_observed' CHECK (reason ~ '^[a-z_]*$'),
  ADD COLUMN phase_since timestamptz,
  ADD COLUMN observation jsonb,
  ADD COLUMN observed_at timestamptz,
  ADD COLUMN next_observation_at timestamptz DEFAULT now(),
  ADD COLUMN observation_lease_until timestamptz,
  ADD COLUMN observation_number bigint NOT NULL DEFAULT 0 CHECK (observation_number BETWEEN 0 AND 1000000000000),
  ADD COLUMN observation_failures integer NOT NULL DEFAULT 0 CHECK (observation_failures BETWEEN 0 AND 1000000000),
  ADD COLUMN observation_error text,
  -- What the server writes must not stop whoever reads it, as for request.
  ADD CHECK (isfinite(phase_since) AND isfinite(observed_at) AND isfinite(next_observation_at) AND isfinite(observation_lease_until)),
  ADD CONSTRAINT capacity_observation CHECK (
    jsonb_typeof(observation) = 'object'
    AND jsonb_typeof(observation->'conditions') = 'array' AND jsonb_typeof(observation->'resources') = 'array'
    AND jsonb_typeof(observation->'projected') = 'array'
    AND NOT jsonb_path_exists(observation, '$ ? (@.on_main.type() != "boolean" || @.commit.type() != "string" ||
      @.request.type() != "string" || @.plan.type() != "string" || @.mergeability.type() != "string")')
    AND NOT jsonb_path_exists(observation, 'strict $.conditions[*] ? (@.type() != "object" || @.*.type() != "string")', '{}', true)
    AND NOT jsonb_path_exists(observation, 'strict $.projected[*] ? (@.type() != "object" || @.*.type() != "string")', '{}', true)
    AND NOT jsonb_path_exists(observation, 'strict $.resources[*] ? (@.type() != "object" || @.*.type() != "string")', '{}', true)
    AND (observation->'parameters')::text ~ '^(null|\{("[a-z0-9_]+": ("([^"\\]|\\.)*"|-?[0-9]{1,18})(, )?)*\})$');

CREATE INDEX capacity_due ON capacity (next_observation_at) WHERE next_observation_at IS NOT NULL;

ALTER TABLE event
  DROP CONSTRAINT event_type,
  -- A later migration that adds a type replaces this list.
  ADD CONSTRAINT event_type CHECK (category = 'administration' OR (category, type) IN (
    ('intent', 'request.accepted'),
    ('gitlab_write', 'request.branch_created'), ('gitlab_write', 'request.submitted'), ('gitlab_write', 'request.delivery_failed'),
    ('gitlab_observation', 'request.merged'), ('gitlab_observation', 'request.rejected'),
    ('gitlab_observation', 'request.reopened'), ('gitlab_observation', 'request.conflict'),
    ('gitlab_observation', 'desired_state.changed'), ('provider_observation', 'capacity.observed'),
    ('lifecycle', 'request.not_submitted'), ('lifecycle', 'request.superseded'),
    ('lifecycle', 'request.succeeded'), ('lifecycle', 'request.failed'),
    ('lifecycle', 'capacity.phase_changed'), ('lifecycle', 'capacity.ended'), ('lifecycle', 'capacity.revived')));

GRANT UPDATE (phase, reason, phase_since, observation, observed_at, next_observation_at, observation_lease_until,
  observation_number, observation_failures, observation_error) ON capacity TO a2p_server;
