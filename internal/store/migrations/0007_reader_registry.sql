-- Who reads the catalog (ADR-0017). Apart from agent and credential: a reader has no policy, no
-- profile and no Capacity, and no query for agents can return one. A name does not change.
CREATE TABLE reader (
  id          text PRIMARY KEY CHECK (id LIKE 'rdr-%'),
  name        text NOT NULL UNIQUE,
  description text NOT NULL,
  status      text NOT NULL CHECK (status IN ('active', 'revoked')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  created_by  text NOT NULL DEFAULT session_user
);

-- No table says when one was used: the authentication of a reader writes nothing.
CREATE TABLE reader_credential (
  id         text PRIMARY KEY,
  reader_id  text NOT NULL REFERENCES reader,
  digest     bytea NOT NULL UNIQUE CHECK (length(digest) = 32),
  created_at timestamptz NOT NULL DEFAULT now(),
  created_by text NOT NULL DEFAULT session_user,
  expires_at timestamptz,
  revoked_at timestamptz
);

-- The administration of readers is recorded like that of agents: the server's role cannot say it.
-- Such an event has no agent: its data names the reader.
ALTER TABLE event
  DROP CONSTRAINT event_type_administration,
  ADD CONSTRAINT event_type_administration CHECK ((category = 'administration') = (type IN (
    'agent.created', 'agent.imported', 'agent.updated', 'agent.suspended', 'agent.reactivated', 'agent.revoked',
    'policy.changed', 'credential.created', 'credential.expiring', 'credential.revoked',
    'capacity.imported', 'request.imported',
    'reader.created', 'reader.credential_created', 'reader.revoked'))),
  ADD CONSTRAINT event_names_reader CHECK (type NOT LIKE 'reader.%' OR agent_id IS NULL AND data->>'reader_id' LIKE 'rdr-%');
-- The events of one reader, for a2p reader inspect.
CREATE INDEX event_reader ON event ((data->>'reader_id'), id)
  WHERE type IN ('reader.created', 'reader.credential_created', 'reader.revoked');

-- The server reads them, digests included, and changes neither: it has no right to lock a row.
GRANT SELECT ON reader, reader_credential TO a2p_server;
