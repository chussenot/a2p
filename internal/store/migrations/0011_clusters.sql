-- The cluster of a placement, by its name in the configuration, empty for that of a2p (ADR-0025). The former server,
-- which works on this schema during a rollout, does not say it, and knows no other cluster.
ALTER TABLE placement ADD COLUMN cluster text NOT NULL DEFAULT '';

GRANT INSERT (cluster) ON placement TO a2p_server;
