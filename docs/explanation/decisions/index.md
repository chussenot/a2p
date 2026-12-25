---
title: Decisions
description: The architecture decision records.
audience: contributors
---

# Decisions

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-record-architecture-decisions.md) | Record architecture decisions | Accepted |
| [0002](0002-local-platform.md) | The local platform is installed from the repository by Argo CD | Accepted, source superseded by 0009 |
| [0003](0003-gitlab-single-container.md) | GitLab runs in the cluster as one container | Accepted |
| [0004](0004-crossplane-packages.md) | Crossplane packages come from a registry on this machine | Accepted |
| [0005](0005-terraform-gitlab-ci.md) | Terraform is a third way to provide resources, applied by GitLab CI | Accepted |
| [0006](0006-capacity-model.md) | A Capacity is a file on main, and its status is computed | Accepted |
| [0007](0007-git-only-writes.md) | The server only writes merge requests | Accepted, memory and lock superseded by 0012 and 0013 |
| [0008](0008-acp-boundary.md) | UCP describes Capacity, ACP does not | Accepted |
| [0009](0009-gitlab-gitops-source.md) | Argo CD reads the cluster's GitLab | Accepted |
| [0010](0010-postgresql.md) | a2p keeps its records in PostgreSQL | Accepted |
| [0011](0011-agent-identity.md) | Agents are records with an id, administrators are database logins | Accepted |
| [0012](0012-request-and-audit-data.md) | What a2p records, and what it only copies | Accepted |
| [0013](0013-consistency-and-observation.md) | Record first, deliver from the record, observe in the background | Accepted |
| [0014](0014-services-and-attachments.md) | Services and attachments are Capacities, and Argo CD makes the credentials | Accepted |
| [0015](0015-go-server-typescript-plugin.md) | The server stays in Go, and TypeScript is for the Backstage plugin only | Accepted |
| [0016](0016-capability-versions.md) | A new field needs a new version of the capability, and the former one is still served | Accepted |
| [0017](0017-read-only-catalog-access.md) | A reader sees every Capacity over HTTP and can write nothing | Accepted |
