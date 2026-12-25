-- What a2p registry import records is an act of administration: the server's role cannot say it.
ALTER TABLE event
  DROP CONSTRAINT event_type_administration,
  ADD CONSTRAINT event_type_administration CHECK ((category = 'administration') = (type IN (
    'agent.created', 'agent.imported', 'agent.updated', 'agent.suspended', 'agent.reactivated', 'agent.revoked',
    'policy.changed', 'credential.created', 'credential.expiring', 'credential.revoked',
    'capacity.imported', 'request.imported')));
