# capacity-lifecycle

## MODIFIED Requirements

### Requirement: Desired state is the file on main
The desired state of a Capacity SHALL be one file, at a path derived from its kind and name and from the module and the placement that were recorded for it, on the branch `main` of the GitLab project. It holds the owner and the parameters, and the settings of its offering when it has any. A file on another branch, or an open merge request, SHALL NOT be reported as desired state.

#### Scenario: Request not merged
- **WHEN** the merge request that adds the file is open
- **THEN** the condition `Accepted` is `False` and the phase is `requested`

#### Scenario: Request merged
- **WHEN** the file is on `main`
- **THEN** the condition `Accepted` is `True` with the source `gitlab`

#### Scenario: Same name in two placements
- **WHEN** an agent has `redis.orders` in one placement and anyone requests `redis.orders` that would be made in another
- **THEN** the outcome is that of a name that is taken, also when the database does not know the first one and only `main` has its file
