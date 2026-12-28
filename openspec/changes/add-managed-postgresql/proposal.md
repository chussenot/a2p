# Proposal

## Why

The `postgresql` of today is one pod with one volume, and its description says so: no backup, no second pod. That is right for a prototype and wrong for data that matters. RDS and Cloud SQL give what is missing. An agent that has a database today should ask for a better one with another word and connect in the same way: this is the test of whether a
type of Capacity and the way it is made are really two things.

## What Changes

- Offerings `managed-small` and `managed-ha` of the kind that exists, made by Terraform on RDS or Cloud SQL.
- Backups with recovery to a point in time, encryption in transit that is enforced, no public address, an engine version that is stated, protection against deletion.
- Attachments work as they do, with a job that reaches the database of a cloud and gets its administrator's password from the cloud for that moment.
- A release leaves the backups for the days that the plan states, and the provider removes them.
- The address of a managed database is known when it is requested: its name comes from the order and its domain from the placement. So a connection is still made without reading anything.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `capacity-postgresql`: plans that are managed, beside those in the cluster.
- `capacity-attachment`: a service outside the cluster.

## Scope

In: both clouds with one engine, Terraform; one size and one highly available plan; restore of a backup into a new Capacity by the platform.

Out:

- Crossplane for databases: possible by the same contract, not recommended, built by nobody until someone needs it.
- MySQL, Redis and others as managed services: each another change, which then has this one to copy.
- Migration of data from a pod to a managed database; replicas for reading; upgrades of the major version; a restore that an agent requests.
- Login by IAM. It limits what a client can use, and an open connection outlives a revocation; passwords of attachments can be ended at once.
- Making networks: the placement names those that exist.

## Dependencies

`add-object-storage-on-aws` and `add-object-storage-on-gcp` for the accounts, roles and modules; on each cloud, a network path from the cluster to the database.

## Impact

`internal/capacity/postgresql.go`, `internal/runplane/{terraform,argocd}`, `terraform/modules/{aws,gcp}/postgresql`, `platform/attachment/`, `terraform/bootstrap/*` (rights for databases), `scripts/e2e.py`.
