# Traceability

Epic: a2p-3gl. The first bead implements the requirement; the others prove it on the cluster and review it.

| Capability | Requirement | Beads |
|---|---|---|
| agent-access | Credentials of services stay in the cluster | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| agent-access | A policy lists the values an agent may use | a2p-3gl.2, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | A kind belongs to a version | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | Connection of a Capacity | a2p-3gl.3, a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | A connection is a reference | a2p-3gl.3, a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | What a kind says in 2026-12-25 | a2p-3gl.2, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | A refusal that the negotiated version cannot name | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | Operations | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | Kinds | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | List the agent's Capacities | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | Change a Capacity | a2p-3gl.2, a2p-3gl.6, a2p-3gl.8 |
| capacity-api | Business outcomes | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Parameters of an attachment | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | One alias in a namespace | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | User of an attachment | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | An attachment joins Capacities of one agent | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | File of an attachment | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | The credential is made in the cluster | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | The job delivers only when it must | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Rights of the jobs | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | The password is nowhere else | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Objects of an attachment stay with its owner | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | References are checked at the acceptance only | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | A removed attachment is not made again | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Phase of an attachment | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | A repair is not a delivery | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | The Secret is not read | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Rotation | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | A rotation ends what the former password opened | a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Jobs in the pod of a service do not add up | a2p-agh.3, a2p-83h.3, a2p-3gl.8 |
| capacity-attachment | A rotation only goes up | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | A release ends the credential | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | A dropped user stays dropped | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | An attachment that Argo CD cannot end | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | What an attachment names cannot be released | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Order of the refusals of an attachment | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | What an attachment names can be unknown | a2p-3gl.6, a2p-3gl.8 |
| capacity-attachment | Use is decided by the registry | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-history | An administrator can release a Capacity | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-lifecycle | Ready needs live evidence | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-lifecycle | Reconciliation is separate from execution | a2p-3gl.4, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | Parameters of a redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | File of a redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | Resources of a redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | A redis needs a credential | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | Stated limits of a redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | Evidence for a ready redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-redis | End of a release of a redis | a2p-3gl.3, a2p-3gl.6, a2p-3gl.8 |
| capacity-requests | One open change per Capacity | a2p-3gl.5, a2p-3gl.6, a2p-3gl.8 |
| capacity-requests | Replay | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| ucp-discovery | Business profile | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| ucp-discovery | Authority of the declared schemas | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
| ucp-discovery | Version and capability negotiation | a2p-3gl.1, a2p-3gl.6, a2p-3gl.8 |
