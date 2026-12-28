-- Where a Capacity is. The former server, which works on this schema during a rollout, does not say it: what
-- it makes is in the placement of the code.
ALTER TABLE capacity
  ADD COLUMN placement text NOT NULL DEFAULT 'local' CHECK (placement ~ '^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$');

-- What a2p decided beside the parameters, as it will be in the file: later nobody asks the configuration, which
-- can be another one by then. There is none for what the code offers.
ALTER TABLE request
  ADD COLUMN settings jsonb,
  -- What the server writes must not stop whoever reads it.
  ADD CONSTRAINT request_settings CHECK (
    jsonb_typeof(settings) = 'object'
    AND (settings->'offering')::text ~ '^\{("[a-z0-9_]+": ("([^"\\]|\\.)*"|-?[0-9]{1,18})(, )?)*\}$'
    AND jsonb_typeof(settings->'service') = 'string');

-- What the name of a placement stands for, from the first Capacity in it on. Nobody changes it.
CREATE TABLE placement (
  name          text PRIMARY KEY,
  provider      text NOT NULL,
  account       text NOT NULL,
  region        text NOT NULL,
  first_used_at timestamptz NOT NULL DEFAULT now()
);

GRANT INSERT (placement) ON capacity TO a2p_server;
GRANT INSERT (settings) ON request TO a2p_server;
GRANT SELECT, INSERT (name, provider, account, region) ON placement TO a2p_server;
