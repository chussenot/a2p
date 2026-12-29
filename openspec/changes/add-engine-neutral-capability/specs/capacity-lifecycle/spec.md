# capacity-lifecycle

## MODIFIED Requirements

### Requirement: Conditions name their source
Every inspected Capacity SHALL report three conditions, `Accepted`, `Applied` and `Available`, each with a status `True`, `False` or `Unknown`, a machine-readable reason, a message and, before `2027-01-01`, its source: `gitlab`, `argocd`, `crossplane` or `kubernetes`. A condition SHALL be what its source said at the time of the observation, or of the dated evidence that counts. One whose source did not answer SHALL be `Unknown`, never a guess.

#### Scenario: Kubernetes does not answer
- **WHEN** GitLab answers and the Kubernetes API does not
- **THEN** `Available` is `Unknown` with the reason `kubernetes_unavailable`, or `provider_unavailable` from `2027-01-01` on, the phase is `unknown`, and the desired state is still reported
