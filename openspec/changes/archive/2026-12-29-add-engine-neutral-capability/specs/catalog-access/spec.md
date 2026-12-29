# catalog-access

## MODIFIED Requirements

### Requirement: What the catalog says of one Capacity
An entry of the catalog SHALL have the parameters, the phase and the reason that an inspection would give its owner, whatever version that owner negotiated, with the reasons of `2026-12-25`, and the time of the observation. A Capacity whose inspection in the latest version answers `not_found` SHALL NOT be listed. Until its first observation an entry SHALL have the phase `unknown`, the reason `not_observed` and no `observed_at`.

#### Scenario: Not observed yet
- **WHEN** the registry has a Capacity and no observation of it, as after `a2p registry import`
- **THEN** its entry has the phase `unknown`, the reason `not_observed`, and no `observed_at`

#### Scenario: Owner of a former version
- **WHEN** the owner of a `redis` has a profile that declares `2026-12-24` only
- **THEN** the catalog has the `redis`, which the owner's own list does not

#### Scenario: Same as its owner sees
- **WHEN** a reader lists the catalog and the owner of a Capacity inspects it at the same time in `2026-12-25`
- **THEN** both have the same parameters, phase and reason
