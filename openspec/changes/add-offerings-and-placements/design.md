# Design

Decision: [ADR-0019](../../../docs/explanation/decisions/0019-offerings-and-placements.md).

## Configuration

```json
{
  "placements": [
    {"name": "local-b", "provider": "kubernetes", "environment": "development",
     "argocd": {"project": "a2p-local-b", "repository": "http://gitlab.gitlab.svc/root/a2p.git", "revision": "main"}}
  ],
  "offerings": [
    {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b", "local"],
     "description": "64 MiB, 256 MiB of storage", "settings": {"memory_mib": 64, "storage_mib": 256}},
    {"kind": "attachment", "module": "argocd", "placements": ["local-b"], "description": "For services of local-b", "settings": {}}
  ]
}
```

| Member of a placement | Meaning |
|---|---|
| `name` | `^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$`. It means one place for ever: the first Capacity in it records provider, account and region, and a server whose configuration says something else does not start |
| `provider` | `kubernetes`, `aws` or `gcp` |
| `account`, `region`, `residency` | For a cloud. Refused for `kubernetes` |
| `environment` | A word for people and labels |
| `argocd`, `terraform`, `crossplane` | What this engine needs to know of the place. Never a credential, a role's secret or a token |

`local` always exists: provider `kubernetes`, with today's constants. It can be declared to change `argocd` in it, for files of format 2.

Every placement of the provider `kubernetes` is in the cluster that a2p reads. It has one client for one cluster, and the host names of services hold in that cluster only. Another cluster needs a client per placement: `prepare-production` adds it, with the first second cluster. Until then a member `cluster` is unknown, and refused.

| Member of an offering | Meaning |
|---|---|
| `kind`, `plan` | The plan is absent for a kind without the parameter `plan` |
| `module` | One that executes the kind |
| `placements` | At least one, in the order of preference |
| `settings` | Checked by the module |
| `description` | Added to the parameter `plan` that an agent reads |

The plans of the code are offerings too, of `local`, by the module of today, in format 1. Their names keep their meaning: a declared offering cannot be called `small` or `medium` where the code has these. For `namespace` and `attachment`, which have no plans, a declared one takes the place of the code's, for new Capacities. A `namespace` can be declared once its module has a format with a placement for it (`run-terraform-per-capacity`). `cache` and `gitlab-group` cannot be declared: their modules have no format with a placement for them, and nothing needs one.

An offering that is taken out of the configuration gives nothing new and disturbs nothing that exists: the file has all that its Capacity needs. So there is no second way to close one.

## Who may use what

| | The policy names the kind | names the plan | names the placement |
|---|---|---|---|
| Plan of the code, placement `local` | needed | as today: no list allows all | `local` is there when the policy has no `placements` |
| Declared plan | needed | **needed** | needed |
| Declared offering of a kind without plans | needed | | needed |

```json
{"max_open_changes": 5, "placements": ["local", "local-b"], "kinds": {"redis": {"values": {"plan": ["small", "tiny"]}}}}
```

`a2p agent update --policy` does not know the server's configuration, so it cannot refuse a placement that does not exist. Such a name opens nothing. The command prints the placements of the policy, so that a typing error can be seen. A plan that the code does not know can no longer be refused by the command for the same reason: it
says "not a plan of a2p itself", and sets it.

## Choice

At the acceptance, in the transaction: the offering for kind and plan; its placements in order; the first one that the policy lists. None: `limit_exceeded` on the parameter `plan`, with the plans that this agent can have. The answer names no placement.

A change and a release take what was recorded. An offering that is gone, or a policy that lost the placement, does not stop a change of what exists or its release: the policy is asked for the kind and the limits, as today.

**A kind that goes where its service is.** An `attachment` is made in the placement of its service, and nothing is chosen. It still has an offering, which says what the operator decides about it there: module and settings. So such a kind can have one offering per placement and module, and the one of the service's placement is taken. The code has that of `local`. When there are two, the kind says which: an `access` (`add-object-storage-on-aws`) goes by the module of its service, an `attachment` has one module only. A placement that offers a kind which is connected in this way
must have one, or the server does not start: otherwise its services could be made and not be used. Its namespace can be of any placement in the same cluster. A policy opens such a kind by its name; the placement was opened with the service.

A name is free when it is free at every path that a configured module and placement can give the kind, the one of format 1 included; that is one read for each of them at a creation. Resources of two Capacities cannot collide, because a kind and name exist once in all placements. For everything after the creation the recorded path is read, and no other.

## What is recorded

A request is accepted now and delivered later, perhaps by another server and after the configuration changed. So the acceptance records, in its transaction, all that the file will say: the placement with the Capacity, and with the *request* what offering and placement put into the file now, which is the settings, the project, the repository and the revision; for a change or a release, those of the file on `main`. Delivery renders from the record and never looks at an offering; so does what a released Capacity says of its remains.
A rollout that is merged while a change waits meets it in Git, which merges line by line or reports a conflict.

## Module and file

```go
type Order struct { /* … */ UID string; Placement capacity.Placement; Settings *capacity.Settings }
type Settings struct { Offering Parameters; Placement jsontext.Value; Service string } // what was decided beside the parameters, nil for what the code offers
type Description struct { /* … */ Providers map[string][]string } // for each kind: of the placements in which it can make it
type Module interface { /* … */ CheckOffering(capacity.Offering, []capacity.Placement) []error }
```

`Settings.Placement` is the member of the placement that has the name of the module, as the operator wrote it: the module alone reads it. `Settings.Service` is the `uid` of the service of an attachment. `Order.Placement` comes without the members of the modules, so that a module cannot take today's configuration for what was recorded.

- Format 2 of `argocd`: the Application of today, in the project, cluster, repository and revision of the placement, with the settings of the offering as values. `Parse` reads plan, settings, repository and revision *from the file* and checks their form, instead of
  comparing them with a table: so a changed offering makes no file unreadable. The rest is still compared whole.
- What is observed is compared with the file on `main`, not with the offering.
- A change that an agent requests keeps the settings and the revision that the file has: an agent changes its parameters, never what the platform decided. New settings reach a Capacity that exists by a reviewed rollout only (`operate-control-plane`).
- `uid` is the id that a2p gives a Capacity when it accepts its creation; another one of the same name later has another. In format 2 it is a value of the file, with that of the service for an attachment, so that an import finds both.
- The record in the commit and in the merge request gets `module`, `placement`, `format` and `uid` when they are not those of the code, so that an import can tell them for a Capacity that is not on `main`. The import takes the `uid` from the file or from there, and makes a new one only for format 1: with another `uid`, no state and no proof of an end would be found again. A `uid` that two Capacities claim is named, and neither is imported. A record of a plan that the code does not know is read, not dropped: its plan is checked for its form only.
- The path has the module, so that two modules never share a directory, and the placement, so that one parent Application, one `AppProject` and later one role have exactly one directory.

A name stays unique per kind over all placements, because `redis.orders` is an identity.

## Platform

`platform/apps/a2p-placement-local-b.yaml` applies `capacity/argocd/local-b/`, recursively, in the project `a2p-requests`, which allows Applications in the namespace `argocd` only. Each of these belongs to the project `a2p-local-b`, which allows the namespaces that the charts of services make and those of agents, what these charts
install, and no cluster role. That is stricter than the project `default` of today, whose Capacities stay as they are. `a2p-placement-local` does the same for `capacity/argocd/local/`, whose Applications are in `default` as long as the configuration does not declare `local`.

Its destination names the namespace `argocd`, and the project `a2p-local-b` allows a destination without a namespace, which is what a2p writes: Argo CD does nothing for an Application whose own destination its project does not allow, and says so in its status only.

The parents of format 1 go to the project `a2p-requests` too, and that of the groups to `a2p-groups`, which allows groups of GitLab in their namespace. In `default`, a merged file in `platform/a2p-redis/` could hold any object of the cluster, a cluster role included, and a policy on Applications would not see it.

An Application in the namespace `argocd` can name any project, any repository, a branch, and values of its own. A merged file could so point at a branch that a stolen token can push to later, without a merge. Review is not enough against that. An admission policy fails closed on every Application but the platform's own. A name does not make one: a requested file can choose its name, and Argo CD would then overwrite the platform's. The platform's own are those whose annotation `argocd.argoproj.io/tracking-id`, which Argo CD writes over that of any file, says that the platform's root Application delivered them. The root itself, which `scripts/platform.sh` applies, is known by its name and by having no such annotation: a requested file with its name would get the one of its parent. The same annotation says which placement any other one is of, and an Application does not change it: so no placement takes over what another has. Argo CD's option `FailOnSharedResource` is not used: one file with a taken name would stop the whole parent, and so every agent of the placement.
For the others:

- its project, repository, revision and chart are together among those that the parameter object of the policy lists for its parent. `platform/` has that object: a2p's configuration does not decide it;
- its name is that of the chart's Applications with the value `name`;
- of the source, only `helm.valuesObject` may be there: no `parameters`, `values`, `fileParameters`, `plugin`, `kustomize`, `directory`, nor `spec.sources`;
- the keys of `valuesObject` are among those that the parameter object lists for the chart, and none is an image, a command or a right: those are constants of a chart that is made for format 2. Otherwise a file could keep the chart and replace what it runs. Each value is a whole number or one word, because the charts write it into their manifests: a line break would add to them;
- its destination is the cluster itself, without a namespace, as a2p writes it: the chart knows the namespace;
- it has no finalizer but those of Argo CD. One of its own would keep it there after its file is gone, and Argo CD carries out an operation also in an Application that is being deleted. So such a one is compared like any other;
- the file has no `operation`, which would synchronize another revision, no `status`, and no annotation that changes how Argo CD applies it.

The policy does not look at what Argo CD notes in an Application, nor at a refresh or at the end of one: only at a new one and at a change of what a file says. So a list that gets shorter stops no Capacity that exists.

Applications of format 1 satisfy the same rules today, so the policy covers them too: that is checked on the golden files.

## Security

| Attempt | Stopped by |
|---|---|
| An agent names a placement | There is no such parameter: `invalid_parameters` |
| An agent asks for a plan of a placement it may not use | Policy, before anything is written; the message does not name the placement |
| Someone adds a placement or a plan to the configuration | No policy has it |
| A merged file installs something else, follows a branch, or gives the chart another image | Admission on the Application and the keys of its values; `AppProject` on what it installs; review |
| A merged file takes the name of one of the platform's Applications | Admission, by who delivered it |
| The configuration gives an old placement a new account | The recorded identity of the placement |
| A setting that holds a credential | The module knows its settings by name and type; none is free text of more than 64 characters |

## Migration and compatibility

- Migration `0010` only adds: `capacity.placement text NOT NULL DEFAULT 'local'`; `request.settings jsonb`, empty for the plans of the code; the table `placement` with name, provider, account, region and the time of its first use, which nobody changes; the rights to insert them. The default stays, because the former server inserts without it.
- Work is handed out by module, format *and* placement (`record-executions`). The server of `record-executions` knows no placement, but every declared offering makes a format that it does not have, so it leaves them alone. A server from before that would not: offerings are declared only once no such server runs, which the how-to says first.
- A configuration and a policy of the version before mean what they meant.
- Both released versions of the capability: `values` of `plan` can have more entries for an agent whose policy names them. That is what the member says already. No other difference.
- `registry import` lists the directories of today and `capacity/`. A file whose module or placement is not configured is named and not imported.
- Way back: take the offerings out, and release their Capacities before the placement or the program goes: the former program does not read format 2.

## Tests

Unit: every fault of a configuration; the table above, row by row; choice with one, two and no allowed placement. Conformance for format 2. Store: the migration. Cluster: the scenario `placements`.

## Acceptance

1. Two agents ask for `redis` with the plan `tiny`. The one with `local-b` gets it there; the one without gets it in `local`; one whose policy does not name `tiny` gets `limit_exceeded`.
2. The offering is changed: both stay `ready`, and a new one has the new numbers.
3. The offering is removed while one Capacity lives and the creation of another waits for its delivery: a new request is refused, the living one is `ready`, the waiting one is delivered with its settings, and both releases work. The placement is removed: the server does not start and says why.
4. After the loss of the database, the import finds both with their placements.
5. All former scenarios pass with a configuration without the new members.
