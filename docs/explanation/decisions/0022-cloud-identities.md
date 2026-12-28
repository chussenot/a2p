---
title: "ADR-0022: A workload reaches a cloud resource as itself, through an access grant, and nobody gets a key"
description: The kind access beside attachments, how AWS and GCP trust a ServiceAccount, what a release revokes and when, and which identities a2p never holds.
audience: contributors
---

# ADR-0022: A workload reaches a cloud resource as itself, through an access grant, and nobody gets a key

Status: Accepted, not yet proven on a real account.

## Context

An attachment brings a user and a password to a namespace ([ADR-0014](0014-services-and-attachments.md)). A bucket or a queue has no users. Its cloud knows identities, and both clouds can trust the ServiceAccount of a pod without any
secret. A key in a Secret would work too, would live until somebody deletes it, and would be the first credential of a cloud that a2p's platform hands out.

## Decision

- **A kind `access`**: a service, a namespace of the same agent, the name of a ServiceAccount in it, and a role, `read-only` or `read-write`. It is a Capacity: requested, reviewed, observed, released.
- **It is not an attachment.** There is no Secret, no alias and no rotation. A kind says which of the two it takes.
- **It is made by the module of the service**, in the placement of the service. Owner of the grant and owner of the resource are then one engine.
- **The engine checks the owners again.** a2p checks them at the acceptance; a file that somebody merges without a2p is refused by the program of the job, or by a job of the chart.
- **AWS**: a role per grant that trusts the issuer of the cluster for this one `namespace:serviceaccount`, with a policy for this one resource and the boundary of the placement.
- **GCP**: a binding on the resource itself for the principal of this one ServiceAccount. No service account of Google's in between, except where an API refuses federated principals, as the login of Cloud SQL does.
- **The connection says what a pod needs**: the role on AWS, nothing or a configuration without secret on GCP. a2p does not write into the agent's namespace.
- **A grant does not follow a namespace to another agent.** The name of a namespace that a grant names is given to nobody else, and a2p looks at the owner of the namespace in every observation.
- **A release removes the permission first**, then the identity. `released` says that the grant is gone. A session that already exists can last some minutes more: this is stated to the agent, and measured in the scenarios.
- **a2p holds no role in a cloud**, not even to read. Evidence comes from the engines.
- **Boundaries by the cloud, not by the code**: the role of a placement may create roles only with a permissions boundary (AWS), and grant only listed roles (GCP). A job takes it by an audience of its placement and its command.
- **TLS is a condition of the grant** on AWS, not a policy of the bucket: the role of a placement gets no right to write bucket policies.

## Alternatives not kept

- **EKS Pod Identity.** Simpler for the pod, and it exists on EKS only. The first proof runs on a cluster that is not EKS, and one mechanism is easier to reason about. The agent's contract does not change if a recipe for EKS follows.
- **Access keys and HMAC keys.** They live long, and leak. An organisation can forbid them for that reason, and should.
- **A parameter `service_account` on the bucket.** One grant per resource, and changing it would be a change of the bucket.
- **Static coordinates in a Secret.** They are not secret. They are in the connection.

## Consequences

- Each account of a placement must trust the issuer of each cluster whose workloads use it. This is set up once by whoever administers the account.
- In GKE, the same namespace and ServiceAccount in another cluster of the same project are the same identity. A project serves one trust domain.
- A client that only speaks S3 cannot use Cloud Storage without a key. Its plan says so.
- The role of a placement writes the trust of the roles it makes. If it is taken over, the data of its placement is lost to whoever has it. One account per trust domain bounds that, and a policy of the organisation can close it.
- Whoever controls GitLab controls every placement that trusts it.
- The deletion of a role while a session lives is not documented precisely: the scenario on a real account has to show how long access lasts.
