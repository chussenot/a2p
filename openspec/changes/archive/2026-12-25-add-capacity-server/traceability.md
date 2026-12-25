# Traceability

Epic: a2p-mjx. The first bead implements the requirement; the others complete or prove it.

| Capability | Requirement | Beads |
|---|---|---|
| agent-access | Agents are authenticated | a2p-mjx.5, a2p-mjx.9 |
| agent-access | The agent matches its profile | a2p-mjx.5 |
| agent-access | Policy per agent | a2p-mjx.7, a2p-mjx.5, a2p-mjx.9 |
| agent-access | Ownership | a2p-mjx.7, a2p-mjx.5, a2p-mjx.9 |
| agent-access | GitLab limits the server | a2p-mjx.8, a2p-mjx.9 |
| agent-access | Kubernetes limits the server | a2p-mjx.8, a2p-mjx.9 |
| agent-access | Secrets stay out of git, logs and answers | a2p-mjx.5, a2p-mjx.3, a2p-mjx.9 |
| agent-access | Input cannot act on GitLab | a2p-mjx.1, a2p-mjx.7 |
| agent-access | Audit trail | a2p-mjx.7, a2p-mjx.5, a2p-mjx.9 |
| capacity-api | Operations | a2p-mjx.6, a2p-mjx.7 |
| capacity-api | Kinds | a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Request a Capacity | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Inspect a Capacity | a2p-mjx.6, a2p-mjx.9 |
| capacity-api | List the agent's Capacities | a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Change a Capacity | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Release a Capacity | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Strict input | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Business outcomes | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-api | Protocol errors | a2p-mjx.7, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Identity of a Capacity | a2p-mjx.1, a2p-mjx.7 |
| capacity-lifecycle | Desired state is the file on main | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Conditions name their source | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Phases of a Capacity | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Merged is not provisioned | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Ready needs live evidence | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Reconciliation is separate from execution | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Failure after the merge | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Drift is reported, not repaired | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | Release ends when the resources are gone | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-lifecycle | The latest change is reported apart from the phase | a2p-mjx.1, a2p-mjx.6, a2p-mjx.9 |
| capacity-namespace | Parameters of a namespace | a2p-mjx.1, a2p-mjx.7 |
| capacity-namespace | File of a namespace | a2p-mjx.2, a2p-mjx.1, a2p-mjx.9 |
| capacity-namespace | Resources of a namespace | a2p-mjx.2, a2p-mjx.9 |
| capacity-namespace | Execution of a namespace | a2p-mjx.6, a2p-mjx.1, a2p-mjx.9 |
| capacity-namespace | Evidence for a ready namespace | a2p-mjx.6, a2p-mjx.1, a2p-mjx.9 |
| capacity-namespace | Plan shown with the change | a2p-mjx.6, a2p-mjx.1, a2p-mjx.9 |
| capacity-requests | Only a branch and a merge request | a2p-mjx.3, a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | One file per Capacity | a2p-mjx.1, a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | One open change per Capacity | a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | Idempotency key | a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | Replay | a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | Interrupted writes are completed, not repeated | a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | Limit on open changes | a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | Traceable commits | a2p-mjx.1, a2p-mjx.7, a2p-mjx.9 |
| capacity-requests | The server trusts only its own records | a2p-mjx.1, a2p-mjx.7 |
| capacity-requests | Accepted requests return to GitHub | a2p-mjx.8 |
| serve-command | Command | a2p-mjx.5 |
| serve-command | Configuration | a2p-mjx.5 |
| serve-command | Health and readiness | a2p-mjx.5 |
| serve-command | Structured logs | a2p-mjx.5 |
| serve-command | Bounded work | a2p-mjx.5 |
| serve-command | Graceful stop | a2p-mjx.5 |
| serve-command | No state of its own | a2p-mjx.7, a2p-mjx.9 |
| ucp-discovery | Business profile | a2p-mjx.4, a2p-mjx.9 |
| ucp-discovery | Profile caching | a2p-mjx.4, a2p-mjx.5 |
| ucp-discovery | Authority of the declared schemas | a2p-mjx.4, a2p-mjx.6, a2p-mjx.7 |
| ucp-discovery | The platform advertises its profile | a2p-mjx.4, a2p-mjx.5 |
| ucp-discovery | Platform profile resolution | a2p-mjx.4, a2p-mjx.5 |
| ucp-discovery | Only registered and public profile addresses | a2p-mjx.4, a2p-mjx.5 |
| ucp-discovery | Version and capability negotiation | a2p-mjx.4, a2p-mjx.5 |
| ucp-discovery | Envelope | a2p-mjx.4, a2p-mjx.6, a2p-mjx.7 |
| ucp-discovery | Transport security | a2p-mjx.5, a2p-mjx.4 |
| ucp-discovery | Stated conformance | a2p-mjx.6, a2p-mjx.9 |
