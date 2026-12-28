# Design

Context: [scenario C](../../../docs/explanation/run-plane/scenarios.md#c-managed-postgresql). Why Terraform: [the matrix](../../../docs/explanation/run-plane/clouds.md#terraform-or-crossplane).

## The contract of the kind

What an agent has today and keeps: `plan`; a `connection` with host and port; attachments with the keys `host`, `port`, `username`, `password`, `database`, `url`, `rotation`; the database `app`; a user that owns nothing of the administrator's. What depends on the plan: size, backups, availability, where it is.

Plans of the configuration:

```json
{"kind": "postgresql", "plan": "managed-small", "module": "terraform-aws", "placements": ["aws-dev-eu"],
 "description": "PostgreSQL 18, 2 vCPU, 4 GiB, 20 GiB that grow to 100. Backups of 7 days, to any second. One zone.",
 "settings": {"root_module": 1, "version": "18", "class": "db.t4g.medium", "storage_gib": 20, "max_storage_gib": 100, "backup_days": 7, "zones": 1}}
```

`class` is the provider's word, so an offering has one provider. `managed-small` on both clouds is two offerings with two names if both are offered to one agent; if each agent has one cloud, the names can be equal in two installations.

## Resources

| | RDS | Cloud SQL |
|---|---|---|
| Instance | `db_instance`, or Multi-AZ for `zones: 2` | `sql_database_instance`, `ZONAL` or `REGIONAL` |
| Network | Subnet group and security group of the placement; not public | Private address by the placement's network; no public one |
| TLS | `rds.force_ssl` in a parameter group | `ENCRYPTED_ONLY` |
| Administrator | Password made and rotated by RDS in Secrets Manager | `password_wo` from an ephemeral random value, written to Secret Manager |
| Database `app` | `db_name` | `sql_database` |
| Backups | `backup_retention_period`, stated: the API's default is one day | Point-in-time recovery on, stated |
| Protection | `deletion_protection` | `settings.deletion_protection_enabled` |
| Growth | `max_allocated_storage`; storage above the stated is `matching` | `disk_autoresize_limit`, likewise |
| Versions | Minor ones by the provider in a stated window; major never by itself | the same |

Changes are applied at once (`apply_immediately`): a change of the class or of the storage is a rollout that a person merges, and that is when it interrupts. So nothing waits for a window, and no state "pending" is needed. The root module's output `health` follows the instance's status: *available* works; *creating*, *modifying*, *backing-up* are pending; *stopped*, *failed*, *storage-full* are broken.

### The address

The published schemas say that a connection has a host, whatever the phase, and that nothing is read for it. So the host must be known before the database exists:

| | Host | Known because |
|---|---|---|
| RDS | `a2p-pg-<name>-<uid12>.<domain>` | The rest of an endpoint is the same for all instances of an account and region. It is the member `postgresql_domain` of the placement |
| Cloud SQL | The same form, in a private DNS zone of the placement | The root module writes the record |

`a2p-terraform` compares the endpoint that the provider reports with the expected one, and reports a failure when they differ. So a wrong `postgresql_domain` is found at the first database.

TLS: on RDS, clients verify the name against Amazon's certificates (`verify-full`). On Cloud SQL the name is ours, so they verify that the certificate is of the authority of *this instance* (`verify-ca`), which no other instance has. The plan's description says which.

## Attachments

An attachment to a managed database is made by the module `argocd`, as every attachment, in the placement of its service: `capacity/argocd/<placement>/attachment/<name>.json`, format 2, with the chart `platform/attachment-managed` instead of `platform/attachment`. The placement has the member `argocd` for that. The operator declares the offering of `attachment` for this placement, with the module `argocd`. Host, port, resource name and plan come from `Order.Service`: kind, name, `uid` and plan of the service are what a2p recorded, and nothing is read
at the acceptance beyond what is read today, that the service is on `main`.

The job of today runs beside the pod of the service. This one runs in `a2p-jobs-<placement>`, a namespace without the ServiceAccount of Crossplane (`run-crossplane-on-aws`):

1. It takes the identity of the placement for attachments, `a2p-attach`, by its ServiceAccount: describe databases and read the administrators' secrets of those that a2p made, nothing else.
2. It waits for the database, at most 40 minutes: an attachment can be requested right after its service.
3. It checks the owner. The tags of the database must have the `uid` of the service and the owner of the attachment, and the agent's namespace the annotation with the same owner. Otherwise it ends as failed, before it has read a secret. In the cluster an admission policy does this by the namespace of the service (`capacity-attachment`, "Objects of an attachment stay with its owner"). Here the job runs in a namespace that belongs to no agent, so the
   policy leaves out the namespaces for jobs, and the job has to look. The job that ends an attachment compares the database only: its user must go also when the agent's namespace went first.
4. It connects with TLS, makes or alters the user, and drops it on a release, with the SQL of today.
5. It writes the Secret into the agent's namespace, as today.

**This job can reach more than the one of today**, which can reach one service: `a2p-attach` can read the administrator's secret of every database in its placement. What keeps it to one is the chart, whose source, values and image admission pins, and not the cloud. The documentation says so. RDS names its secrets by itself, `rds!db-…`, so a rule by name would cover every database of the account: the policy tests the tag that RDS puts on them, or, if the first try
shows that this cannot be done, the root module lists the exact secrets.

What is different on both clouds: the administrator is no superuser. The rights that today's script gives and takes are tried against both in task 1; what cannot be the same is written in the description of the plan.

The Secret gets the certificate authority under the key `ca.crt`, and `url` has the `sslmode`. A new key is no new field of the API: keys are an open list.

## Release

1. The release is refused while attachments exist, by a2p at the acceptance and by `a2p-terraform` for a merge request that a2p did not make: a file on `main` that names the database stops its removal, before the lock is taken off.
2. The merge request says: the database stops; its backups stay as many days as the plan states; a restore is made by the platform. The plan job says the same, whoever wrote the merge request.
3. The job applies the last version of the file once more with `releasing = true` (`prepare` in `root.json`), which takes the protection off: the provider's own, and on Cloud SQL Terraform's too, which is in the state.
4. It removes the instance. RDS keeps the automated backups (`delete_automated_backups = false`) and removes them itself after their days; no final snapshot, which nobody would remove. RDS writes its transaction logs away every five minutes, so the backups can lack the last rows at that moment. Agents could write until their last attachment ended, which was before the release was merged. So the program waits until the latest time that RDS can restore to is later than that merge, at most 15 minutes, and otherwise fails, to be tried again by `finish`. It does not wait for an instance in a state in which nothing is written, `stopped` or `failed`, whose backups would never move on; in every other state it does, also `backing-up`. Cloud SQL makes a final backup with an expiry
   of the same days.
5. On Cloud SQL, the database `app` and its users are resources of their own, which Terraform would delete *before* the instance and so before the final backup. They have `deletion_policy = "ABANDON"` from the beginning, and are in `forget`.
6. If the removal fails, the lock against deletion stays off, encryption and network stay as they are, and the phase is `failed` with `release_failed`; `finish` tries again the next day. If the release is taken back instead, the next apply turns the lock on again, as the file says.

## Restore

By the platform, as a procedure: a new Capacity whose file has the setting `restore_from`, written by a person in a merge request, which the module accepts and an offering cannot have. It is the `uid` of the source. `a2p-terraform` reads the owner in the output `capacity` of the source's state, which outlives its end, and refuses another one, so that a wrong line gives nobody the rows of somebody else. Attachments are requested again. The scenario does it twice per cloud: from a living database to a minute, and from one that was released.

## Failure

| What | Seen as |
|---|---|
| 15 minutes to make it | `provisioning`, `executing`; others are not held up, by the state per Capacity |
| The job's identity expires, one hour | The role's session is 2 hours for this kind; the job's timeout 90 minutes |
| A change of the class | A rollout of settings (`operate-control-plane`), applied when it is merged; `reconciling` until the instance is available |
| Stopped, failed or full | `degraded` at the next refresh, by `health` |
| Changed by hand | `drifted` at the next refresh |
| Zone lost | One zone: `degraded` at the next refresh at the earliest. This is the price of dated evidence, and the reason for alerts of the provider's own |

## Security

- The state has no password: RDS keeps it; on Cloud SQL the argument is write-only. The test that searches the state runs for both modules.
- `a2p-apply` gets the rights for databases with a2p's names, and cannot read a secret's value. `a2p-attach` can read secrets with a2p's names, and change nothing in the cloud.
- a2p, agents and jobs of branches can reach neither the secret nor the database. An agent's pod can reach the port, with a user of its attachment only.
- Tried: an attachment, merged without a2p, of one agent to the database of another; a `restore_from` of another agent's database; a database removed by hand while it is attached; another namespace's pod with no user; the administrator's login from a pod; a connection without TLS; a public connection.

## Migration and compatibility

`small` and `medium` stay as they are, in the cluster, in format 1. Agents of `2026-12-25` can use a managed plan if their policy names it: `provisioner` is then `terraform`, `resources` lists the provider's types, and `connection` has host and port in every phase, as their schema wants.

## Tests

Modules with a mocked provider; conformance; the scenario per cloud: the former `postgresql` scenario's checks of attachments with a managed plan, then backups and release.

## Acceptance

On each cloud:

1. An agent changes one word and gets a managed database; the pod that used the former one works with the new Secret, without a change of its program apart from TLS.
2. Rotation and release of an attachment as today; the dropped user cannot come back.
3. A row is deleted, and the platform restores to the minute before.
4. After a release, a new Capacity is made from what it left, and has the rows that were written last.
5. An instance that is stopped by hand is `degraded` after the refresh.
6. Two databases and one bucket are requested together: the bucket is `ready` while the databases are being made.
7. The security list.
