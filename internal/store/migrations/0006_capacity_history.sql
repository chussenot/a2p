-- The history of a Capacity and that of an agent are read in pages, the newest first.
CREATE INDEX event_capacity ON event (capacity_uid, id);
CREATE INDEX event_agent ON event (agent_id, id);
