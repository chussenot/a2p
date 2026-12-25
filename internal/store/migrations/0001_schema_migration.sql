CREATE TABLE schema_migration (
  version    integer PRIMARY KEY,
  name       text NOT NULL,
  sha256     text NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now(),
  applied_by text NOT NULL DEFAULT session_user
);
-- The server refuses an older schema, so it must see the version.
GRANT SELECT ON schema_migration TO a2p_server;
