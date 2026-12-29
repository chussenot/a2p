# capacity-observation

## MODIFIED Requirements

### Requirement: Age is visible
An inspected Capacity SHALL carry the time at which its evidence was read from the system that owns the fact. When a living Capacity was not observed for 3 minutes, its phase SHALL be `unknown` with the reason `observation_stale`. When the evidence itself is older than its placement allows, the phase SHALL be `unknown` with the reason `evidence_stale`. In both cases the conditions that rest on it are `Unknown`, with their last status and time in the message.

#### Scenario: Long absence of GitLab
- **WHEN** GitLab has not answered for more than 3 minutes
- **THEN** the phase of a Capacity that was `ready` is `unknown` with the reason `observation_stale`, and it is `ready` again within 60 seconds of GitLab's return

#### Scenario: Evidence too old
- **WHEN** a2p observes a Capacity whose newest evidence is 27 hours old, and its placement allows 26
- **THEN** the phase is `unknown` with the reason `evidence_stale`, and `observed_at` is the time of that evidence

#### Scenario: Evidence within its age
- **WHEN** the newest evidence is 3 hours old, its placement allows 26, and everything matches
- **THEN** the phase is `ready`, and `observed_at` says 3 hours ago
