# Design

Context: [current state](../../../docs/explanation/run-plane/current-state.md), [target](../../../docs/explanation/run-plane/target.md), [ADR-0018](../../../docs/explanation/decisions/0018-execution-modules.md).

## The contract

```go
package runplane

// Order is a Capacity as the control plane decided it: all that a module may know.
type Order struct {
    Kind       *capacity.Kind
    Name       string
    Owner      string // the id of the agent, for an annotation or a tag. A module decides nothing from it.
    Parameters capacity.Parameters
}

type Description struct {
    Name     string   // "argocd": recorded, and part of messages of the start
    Contract int      // the version of this interface that the module was written for
    Engine   string   // "terraform", "crossplane", "argocd": the published provisioner
    Applied, Available string // the sources of the two conditions
    Kinds    []string
}

// Look is one question about a Capacity.
type Look struct {
    Order
    OnMain   bool   // false once the file is gone
    Accepted string // the last commit of main that touched the file; never empty when Execution is asked for
    Log      *slog.Logger
}

type Evidence struct {
    Execution capacity.Execution
    Message   string
    Run       *Run // what executed it, when the engine has a name for it
    Resources []capacity.Resource
}

type Run struct { ID int; URL string }

type Module interface {
    Describe() Description
    File(Order) string // from kind and name alone in this change
    Render(Order) ([]byte, error)
    // Parse completes at, which has what the path says, with what the content says.
    Parse(at Order, content []byte) (Order, error)
    Connection(Order) any
    Observe(context.Context, Look) (Evidence, error)
}
```

- `Order` and `Evidence` grow with later changes: placement, settings, the service that it names, run, time. All modules are in this repository, so the contract grows by a commit that changes them all. `Contract` is checked although it cannot differ yet: it costs one
  comparison, and is what makes a module of another repository fail at the start instead of at a request.
- `Observe` returns an error when GitLab did not answer: the observation is dropped and tried again, as today. When the *engine* did not answer it returns evidence with `execution_unknown` or resources that are `unread`.
- Execution first, then resources, as `facts` does today: an execution that ends in between is not taken for a drift. A `Look` without `Accepted` has no execution.
- What is not in the description, because nothing in a2p would read it: the operations, as every module has all three; the rights that a module needs, which stand in `platform/a2p/access.yaml` and in the reference, and are proven by the scenarios; a version of its
  own, as it is the one of the program; its health, as an engine that does not work shows in the evidence of each Capacity. The provider comes with placements, where the registry compares it.
- `Engine` is what the API publishes as `provisioner`: one of the three values that the released schemas allow.

### What else a module gets

A module is built by `cmd/a2p` with what it reads: small interfaces that `runplane` defines, `Commits` (`Contains`), and in its own package what only it needs, as `Pipelines` and `JobStatus` for Terraform. `*gitlab.Project` and `*kube.Client` satisfy them. That is why
no module imports the server, and a test gives it a fake of two functions. Modules use the types and errors of `gitlab` and `upstream`, so they import these packages; a method that writes is not in the interface they
are given.

"Kubernetes did not answer during this observation, so do not ask again" is state of one `Look`. It moves with `observe` and `live` into a helper of `runplane`, `Sight`, that a module makes for each `Look`.

## Where things go

| Today | Afterwards |
|---|---|
| `capacity.Kind`: `Provisioner`, `Executes`, `Provides` | `Description` |
| `directory`, `render`, `parse`, `connection` of a kind; `Path`, `Directory`, `Render`, `Parse`, `Connection` | The module |
| `Group`, `GroupNamespace` | `runplane/crossplane` |
| `Application`, `SyncRetry`, `ApplicationSource`, `chartValues`, `CacheSource`, `planSource`, the file of an attachment | `runplane/argocd` |
| `namespaceFile` | `runplane/terraform` |
| Name, prefix, version, texts, parameters, plans, `Attachable`, `secretKeys`, `attachmentName`, `Loss`, `Remains`, `ResourceName`, all checks | Stay in `capacity`: they are the contract, and no engine is in them |
| `server/observe.go` | `runplane/terraform` and the helper |
| `server/cache.go`, `attachment.go`, `delivery.go` | `runplane/argocd` |
| `server/group.go` | `runplane/crossplane`, with the delivery of `argocd` |
| `observers` | The registry |
| `capacity.Lookup(...).Executes` in `store` | `store.Sources`, a function from the kind to the two sources, which the store gets when it is opened and keeps with each connection. It needs them where nobody has observed yet: at an acceptance, a decision, an import |

The table of kinds stays a variable of `capacity`: it is a published contract, compiled in. `capacity.Add` stays for the one test that needs a kind of its own, which then also gives the registry a module.

The texts of kinds name an engine in places ("Argo CD is installing the cache"). They move as they are.

## The registry

```go
func NewRegistry(kinds []*capacity.Kind, modules ...Module) (*Registry, error)
func (r *Registry) For(kind string) Module // never nil for a kind that the registry has
```

Around `For` it has what the callers would write several times: the path of a file, the directory of a kind, the description, the sources, the connection.

The clients of GitLab and Kubernetes are made by the command (`Config.Project`, `Config.Cluster`), which gives the same ones to the modules and to `server.New`. `registry import` and the commands of an administrator observe nothing: their modules have no client of
Kubernetes, so these commands do not need its certificate.

The catalog answers without a call (ADR-0017). It gets the registry as an interface with two methods, the description and the connection, so that it cannot observe; its test looks at that interface.

`NewRegistry` returns all faults at once, each on one line. `serve`, `registry import` and `capacity release` use the same constructor, in `cmd/a2p/modules.go`, the one file that names modules.

## Security

- The rights do not change. `TestOnlyWrites` counts the methods of `internal/gitlab` and `internal/kube` that write, and so covers modules, which have no other way out: a module may not import `net`, `net/http`, `os/exec` or a driver of a database *directly*. Indirectly it does, through the clients' packages, so the test reads the imports that a package states and not all that follow from them.
- A module sees the id of the owner and no policy, token or key.

## Migration and compatibility

None to do. Before the first move, a test writes down what `main` has: for each kind and a set of parameters, the bytes of the file (`testdata/files/`), and the evidence for each row of the existing tables of tests. These files are committed first, on the old code, and
never change in this change.

Going back is the former binary.

## Tests

| What | How |
|---|---|
| Same files | Golden files of nine kinds, written by the code before the move |
| Same judgement | The tests of `observe`, `cache`, `group`, `attachment` and `delivery` ask the server as an agent does, so they stay in `server` and run with the real modules. No assertion changes, and what 80 of their rows answer is in `internal/server/testdata/observed.json`, written before the move |
| Same formats | The tests of the files of each kind move to the module that has the format |
| Same answers | The tests of `server` do not change, except where they call a function that moved |
| Conformance | `runplanetest.Run`, called by each module with its constructor. A test breaks each of its rules once |
| Direction | `internal/runplane/imports_test.go` reads the direct imports of each package, what a module takes from the packages of the clients, and whether it calls the conformance test |
| Everything | `scripts/e2e.sh all` on the merged commit, on the cluster |

## Risks

| Risk | Answer |
|---|---|
| A message changes in passing | The tables of tests compare messages; so do the scenarios |
| The scenarios have old faults | They were started on the commit before this change; what failed there is written down and corrected apart, before the move is judged |
| The contract is wrong for clouds | It is internal. Only the files and the API are promises, and neither changes |

## Acceptance

1. No golden file and no assertion changed after the first commit.
2. `grep -ri 'argocd\|crossplane\|terraform\|gitlab.svc' internal/capacity --include=*.go` finds only texts for people and names of kinds.
3. `internal/server` and `internal/store` have no table by the name of a kind and import no module.
4. `mise run check` passes, and `scripts/e2e.sh all` ends with 0 on the merged commit.
