-- How a Capacity is made. The former server, which works on this schema during a rollout, inserts neither:
-- a Capacity without them is of the time when each kind had one module and one format.
ALTER TABLE capacity
  ADD COLUMN module text CHECK (module ~ '^[a-z][a-z0-9-]{0,39}$'),
  ADD COLUMN format integer CHECK (format > 0),
  ADD CHECK ((module IS NULL) = (format IS NULL));

-- What executed a request, in the words of its engine. The pipeline stays: agents read it in the history.
ALTER TABLE request
  ADD COLUMN run_id text,
  ADD COLUMN run_url text,
  ADD COLUMN run_revision text,
  ADD COLUMN run_began_at timestamptz,
  ADD COLUMN run_ended_at timestamptz,
  -- What the server writes must not stop whoever reads it.
  ADD CHECK (isfinite(run_began_at) AND isfinite(run_ended_at));

GRANT INSERT (module, format) ON capacity TO a2p_server;
GRANT UPDATE (run_id, run_url, run_revision, run_began_at, run_ended_at) ON request TO a2p_server;
