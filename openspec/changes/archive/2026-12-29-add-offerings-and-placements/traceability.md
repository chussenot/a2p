# Traceability

Epic: a2p-m38. The first bead implements the requirement; the others prove it and review it.

| Capability | Requirement | Beads |
|---|---|---|
| agent-access | A policy opens placements | a2p-m38.1, a2p-m38.5, a2p-m38.6 |
| agent-access | A policy lists the values an agent may use | a2p-m38.1, a2p-m38.5, a2p-m38.6 |
| capacity-attachment | File of an attachment | a2p-m38.4, a2p-m38.5, a2p-m38.6 |
| capacity-kafka | Parameters of a kafka | a2p-m38.3, a2p-m38.6 |
| capacity-kafka | File of a kafka | a2p-m38.4, a2p-m38.6 |
| capacity-lifecycle | Desired state is the file on main | a2p-m38.3, a2p-m38.6 |
| capacity-mysql | Parameters of a mysql | a2p-m38.3, a2p-m38.6 |
| capacity-mysql | File of a mysql | a2p-m38.4, a2p-m38.6 |
| capacity-offerings | Placements are declared | a2p-m38.1, a2p-m38.2, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | The name of a placement stands for one place | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | Offerings are declared | a2p-m38.1, a2p-m38.2, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | The control plane chooses the placement | a2p-m38.1, a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | An agent does not see where | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | A file states what its offering meant | a2p-m38.3, a2p-m38.4, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | An offering ends in an orderly way | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | An attachment is where its service is | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | A requested Application is what a2p would have written | a2p-m38.4, a2p-m38.5, a2p-m38.6 |
| capacity-offerings | Git alone gives back the placement | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| capacity-postgresql | Parameters of a postgresql | a2p-m38.3, a2p-m38.6 |
| capacity-postgresql | File of a postgresql | a2p-m38.4, a2p-m38.6 |
| capacity-rabbitmq | Parameters of a rabbitmq | a2p-m38.3, a2p-m38.6 |
| capacity-rabbitmq | File of a rabbitmq | a2p-m38.4, a2p-m38.6 |
| capacity-redis | Parameters of a redis | a2p-m38.3, a2p-m38.6 |
| capacity-redis | File of a redis | a2p-m38.4, a2p-m38.6 |
| gitops-source | GitLab is Argo CD's only source | a2p-m38.4, a2p-m38.5, a2p-m38.6 |
| run-plane | A kind can have several modules | a2p-m38.2, a2p-m38.5, a2p-m38.6 |
| run-plane | Work is handed out by placement too | a2p-m38.3, a2p-m38.5, a2p-m38.6 |
| run-plane | The registry is checked before the server listens | a2p-m38.2, a2p-m38.6 |
