# capacity-attachment

## ADDED Requirements

### Requirement: A reference is of the negotiated version
The creation of an attachment SHALL NOT be able to name, as its service, a Capacity of a kind that the negotiated version does not have. The answer SHALL be that to a service of a kind that no version has. An attachment that exists MAY still be changed: its service stays the same, and a credential can always be replaced.

#### Scenario: Service of a later kind
- **WHEN** an agent owns a Capacity of an attachable kind of `2027-01-01`, and its profile declares `2026-12-25` only
- **THEN** an attachment to it has the outcome `invalid_parameters` at `$.parameters.service`, with the message for a service of a kind that does not exist, and nothing is written

#### Scenario: Attachment from before
- **WHEN** this agent made the attachment while its profile declared `2027-01-01`, and asks for a greater rotation in `2026-12-25`
- **THEN** the change is accepted
