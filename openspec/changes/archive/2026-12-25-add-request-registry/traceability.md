# Traceability

Epic: a2p-atw. The first bead implements the requirement; the others prove it end to end. a2p-atw.7 reviews them all.

| Capability | Requirement | Beads |
|---|---|---|
| agent-access | GitLab limits the server | a2p-atw.2, a2p-atw.5 |
| agent-access | Ownership | a2p-atw.1, a2p-atw.5 |
| audit-trail | Requests are recorded as events | a2p-atw.1, a2p-atw.5 |
| capacity-api | Protocol errors | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Idempotency key | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Interrupted writes are completed, not repeated | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Limit on open changes | a2p-atw.2, a2p-atw.5 |
| capacity-requests | One open change per Capacity | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Only a branch and a merge request | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Replay | a2p-atw.2, a2p-atw.5 |
| capacity-requests | The server trusts only its own records | a2p-atw.2, a2p-atw.5 |
| capacity-requests | Traceable commits | a2p-atw.2, a2p-atw.5 |
| database | Versioned migrations | a2p-atw.7 |
| request-registry | A commit on main outranks a missing merge request | a2p-atw.2, a2p-atw.5 |
| request-registry | A request is recorded before GitLab is asked | a2p-atw.2, a2p-atw.5 |
| request-registry | Accepted requests reach GitLab | a2p-atw.2, a2p-atw.5 |
| request-registry | No request stays undecided | a2p-atw.2, a2p-atw.5 |
| request-registry | One request, one merge request | a2p-atw.2, a2p-atw.5 |
| request-registry | Ownership by agent id | a2p-atw.1, a2p-atw.5 |
| request-registry | The owner's decision is recorded | a2p-atw.3, a2p-atw.5 |
| request-registry | What GitLab knows can be taken over | a2p-atw.4, a2p-atw.5 |
