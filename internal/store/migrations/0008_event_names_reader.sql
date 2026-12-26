-- A CHECK passes when it is NULL, as the former one was for an event of a reader without the reader's id.
ALTER TABLE event
  DROP CONSTRAINT event_names_reader,
  ADD CONSTRAINT event_names_reader CHECK (type NOT LIKE 'reader.%' OR agent_id IS NULL AND coalesce(data->>'reader_id' LIKE 'rdr-%', false));
