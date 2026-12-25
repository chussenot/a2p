CREATE TABLE agent (
  id             text PRIMARY KEY,
  name           text NOT NULL UNIQUE,
  owner          text NOT NULL,
  description    text NOT NULL,
  profile        text UNIQUE,
  status         text NOT NULL CHECK (status IN ('active', 'suspended', 'revoked')),
  policy_version integer,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  created_by     text NOT NULL DEFAULT session_user,
  -- An agent recovered from Git has neither, until an administrator gives them.
  CHECK (status <> 'active' OR profile IS NOT NULL AND policy_version IS NOT NULL)
);

CREATE TABLE credential (
  id           text PRIMARY KEY,
  agent_id     text NOT NULL REFERENCES agent,
  digest       bytea NOT NULL UNIQUE CHECK (length(digest) = 32),
  created_at   timestamptz NOT NULL DEFAULT now(),
  created_by   text NOT NULL DEFAULT session_user,
  expires_at   timestamptz,
  revoked_at   timestamptz
);

-- Apart from credential: who may write to a row may also lock it, and the server must not be able
-- to hold up a revocation.
CREATE TABLE credential_use (
  credential_id text PRIMARY KEY REFERENCES credential,
  last_used_at  timestamptz
);

CREATE TABLE policy (
  agent_id   text REFERENCES agent,
  version    integer,
  document   jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  created_by text NOT NULL DEFAULT session_user,
  PRIMARY KEY (agent_id, version)
);
-- Deferred: an agent and its first policy are made in one transaction and name each other.
ALTER TABLE agent ADD FOREIGN KEY (id, policy_version) REFERENCES policy DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE event (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at             timestamptz NOT NULL DEFAULT now(),
  type           text NOT NULL,
  category       text NOT NULL CHECK (category IN
    ('intent', 'administration', 'gitlab_write', 'gitlab_observation', 'provider_observation', 'lifecycle')),
  actor_type     text NOT NULL,
  actor_id       text NOT NULL,
  recorded_by    text NOT NULL,
  agent_id       text REFERENCES agent,
  capacity_uid   text,
  request_id     text,
  correlation_id text,
  source         text NOT NULL,
  previous_state text,
  new_state      text,
  outcome        text,
  error_class    text,
  data           jsonb,
  -- A later migration that adds the types of another category lists them likewise.
  CONSTRAINT event_type_administration CHECK ((category = 'administration') = (type IN (
    'agent.created', 'agent.imported', 'agent.updated', 'agent.suspended', 'agent.reactivated', 'agent.revoked',
    'policy.changed', 'credential.created', 'credential.expiring', 'credential.revoked')))
);

CREATE FUNCTION event_recorded() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.recorded_by := session_user;
  IF NEW.category = 'administration' OR NEW.actor_type = 'administrator' THEN
    IF NOT pg_has_role(session_user, 'a2p_admin', 'MEMBER') THEN
      RAISE insufficient_privilege USING MESSAGE = format('%s is not an administrator of a2p', session_user);
    END IF;
    NEW.actor_type := 'administrator';
    NEW.actor_id := session_user;
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER event_recorded BEFORE INSERT ON event FOR EACH ROW EXECUTE FUNCTION event_recorded();

CREATE FUNCTION event_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE insufficient_privilege USING MESSAGE = 'events are only added';
END
$$;
CREATE TRIGGER event_append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON event
  FOR EACH STATEMENT EXECUTE FUNCTION event_append_only();

GRANT SELECT ON agent, credential, credential_use, policy, event TO a2p_server;
-- Not the id, whose next values it could take away from everybody, nor the time.
GRANT INSERT (type, category, actor_type, actor_id, recorded_by, agent_id, capacity_uid, request_id, correlation_id,
  source, previous_state, new_state, outcome, error_class, data) ON event TO a2p_server;
GRANT UPDATE (last_used_at) ON credential_use TO a2p_server;
