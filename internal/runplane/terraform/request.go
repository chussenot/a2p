package terraform

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// Request is the file of a Capacity in format 2: data, which the root module of this version gets as the
// values of its variable.
type Request struct {
	Format int    `json:"format"` // 2
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	// UID is what the state is kept under, and what says that a resource belongs to this Capacity.
	UID   string `json:"uid"`
	Owner string `json:"owner"`
	// ServiceUID is the id of the Capacity that the parameter service names: another one can have its name later.
	ServiceUID string `json:"service_uid,omitempty"`
	// Target is where a placement in a cloud is, as a2p knows it, and nil for another one.
	Target     *Target             `json:"target,omitempty"`
	Parameters capacity.Parameters `json:"parameters"`
	Settings   capacity.Parameters `json:"settings"`
}

// Target is an account, or a project, of a cloud and a region of it.
type Target struct {
	Account string `json:"account"`
	Region  string `json:"region"`
	// Audience is what the pods of an access present on Google Cloud. It names their pool.
	Audience string `json:"audience,omitempty"`
}

// Trusts says whether the audience is of this pool, projects/N/locations/global/workloadIdentityPools/ID.
func (t Target) Trusts(pool string) bool {
	return strings.HasPrefix(t.Audience, "//iam.googleapis.com/"+pool+"/providers/") ||
		strings.HasSuffix(t.Audience, ".svc.id.goog") && strings.HasSuffix(pool, "/workloadIdentityPools/"+t.Audience)
}

// rootModule is the setting that every offering of this module has: the version of the root module.
const rootModule = "root_module"

var ownerPattern = regexp.MustCompile(`^agt-[0-9a-f]{32}$`)

// name is that of the module for the placements in the cluster. The one for a cloud has the provider after it.
const name = "terraform"

// Module is the name of the one whose Capacities are made in the placements of a provider.
func Module(provider string) string {
	if provider == "kubernetes" {
		return name
	}
	return name + "-" + provider
}

// IsModule says whether a module has files of this form.
func IsModule(module string) bool { return module == name || strings.HasPrefix(module, name+"-") }

// Directory has the files of format 2 of a placement, in one directory for each kind.
func Directory(module, placement string) string {
	return runplane.Root + "/" + module + "/" + placement + "/"
}

// ReadRequest reads the file at a path of main, in the directory of a module and a placement. With an error, the
// request has what could be read: Identified says whether it is enough to end the Capacity.
func ReadRequest(directory, path string, content []byte) (r Request, err error) {
	if err := capacity.DecodeStrict(content, &r); err != nil {
		r = Request{}
		_ = json.Unmarshal(content, &r)
		return r, err
	}
	if err := r.Identified(directory, path); err != nil {
		return r, err
	}
	switch {
	case r.Format != 2:
		return r, fmt.Errorf("the file has format %d", r.Format)
	case r.Target != nil && (r.Target.Account == "" || r.Target.Region == ""):
		return r, errors.New("the file has half a target")
	case r.ServiceUID != "" && !documentUID.MatchString(r.ServiceUID):
		return r, errors.New("the file has no id of its service")
	}
	return r, capacity.Lookup(r.Kind).Fits(r.Parameters)
}

// Identified says whether the file names one Capacity, its owner and its root module, and is where it belongs.
func (r Request) Identified(directory, path string) error {
	switch {
	case !documentUID.MatchString(r.UID):
		return errors.New("the file has no uid")
	case capacity.Lookup(r.Kind) == nil || !capacity.ValidName(r.Name) || path != directory+r.Kind+"/"+r.Name+".json":
		return errors.New("the file is not that of the Capacity which its path names")
	case !ownerPattern.MatchString(r.Owner):
		return errors.New("the file has no owner")
	case r.RootModule() < 1:
		return errors.New("the file names no version of a root module")
	}
	return nil
}

// RootModule is the version of the root module, and 0 when the file has none.
func (r Request) RootModule() int {
	version, _ := r.Settings[rootModule].(int)
	return version
}

// Shard is the scheduled job, from 1 to n, that looks at the Capacity: its id is random already.
func Shard(uid string, n int) int {
	start, _ := strconv.ParseUint(uid[len("cap-"):][:8], 16, 32)
	return int(start%uint64(n)) + 1
}

// IsUID says whether a text has the form of the id of a Capacity.
func IsUID(text string) bool { return documentUID.MatchString(text) }
