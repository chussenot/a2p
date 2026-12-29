package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// place is what the pipelines know of a placement. It is not in the project of requests, and has no secret.
type place struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Region   string `json:"region"`
	// Roles are those of the account of AWS, or the service accounts of the project of Google Cloud, that a job takes
	// with its identity token, for plan and for apply.
	Roles map[string]string `json:"roles"`
	// Federation is what Google Cloud knows GitLab's tokens by: //iam.googleapis.com/ and the name of the provider of a pool.
	Federation string `json:"federation"`
	// Workloads is what a root module has to know of the pods that may use a Capacity, such as who issues their tokens.
	Workloads object `json:"workloads"`
	Terraform struct {
		// Backend keeps one state for each Capacity: {uid} in it becomes the id.
		Backend json.RawMessage `json:"backend"`
		// Provider has the settings of each provider, by its name.
		Provider object `json:"provider"`
	} `json:"terraform"`
}

// root is what this program has to know of a root module, from its root.json.
type root struct {
	dir string
	// Data are the resources with something that cannot be made again.
	Data []string `json:"data"`
	// Forget are settings that end with their resource, and stay in force until then.
	Forget []string `json:"forget"`
	// Prepare says that the module is applied once more, with releasing set, before a release.
	Prepare bool `json:"prepare"`
	// Loss says what a release destroys.
	Loss string `json:"loss"`
}

// job is one run of the program, for one placement.
type job struct {
	command   string
	placement string
	place     place
	module    string // of a2p, whose files these are
	directory string // where they are
	repo      repository
	modules   string
	providers string
	evidence  string
	jobLimit  time.Duration // how long a job can live
	lockWait  time.Duration // how long it waits for the lock of another one
	log       io.Writer
	env       []string // of Terraform, beside that of the job
	// stateExists asks the cluster for the Secret of a state.
	stateExists func(ctx context.Context, namespace, name string) (bool, error)

	// What was read of the newest main, until there is a newer one.
	tree    tree
	history []change
}

// looks says whether the command changes nothing. Its identity could not.
func (j *job) looks() bool { return j.command == "plan" || j.command == "refresh" }

// fetch reads the newest main.
func (j *job) fetch(ctx context.Context) error {
	tip, err := j.repo.main(ctx)
	if err != nil || tip == j.tree.commit {
		return err
	}
	t, err := j.repo.tree(ctx, tip)
	if err != nil {
		return err
	}
	history, err := j.repo.history(ctx, tip)
	if err != nil {
		return err
	}
	j.tree, j.history = t, history
	return nil
}

// wish is what main says of one Capacity.
type wish struct {
	revision string
	request  terraform.Request
	release  bool
}

func (w wish) id() string { return capacity.ID(w.request.Kind, w.request.Name) }

// identity is what the state says of its Capacity.
func (w wish) identity() string { return w.id() + " " + w.request.Owner }

// wants finds out what the files say of a Capacity. With an error, the wish has what could be read.
func (j *job) wants(uid string) (w wish, err error) {
	w.revision = j.tree.commit
	file, err := j.tree.with(uid)
	if err != nil {
		w.request, _ = terraform.ReadRequest(j.directory, file.path, file.content)
		return w, err
	}
	// The id of a Capacity has one path for ever: the first one that main had it at. A copy that came later, and was
	// removed, changes nothing.
	var origin, first string
	var last, removed []byte // what it said last, and that when it was removed
	for _, c := range slices.Backward(j.history) {
		if origin == "" && c.after.uid == uid {
			origin = c.path
		}
		if c.path != origin {
			continue
		}
		if c.before.content == nil {
			first = ""
		}
		if first == "" {
			first = c.after.uid
		}
		if c.after.uid == uid {
			last = c.after.content
		}
		// Whatever was in the file at the end: it is that of the first one which it had.
		if c.after.content == nil && (c.before.uid == uid || first == uid) {
			removed = last
		}
	}
	if file != nil {
		if w.request, err = terraform.ReadRequest(j.directory, file.path, file.content); err != nil {
			return w, fmt.Errorf("%s: %w", file.path, err)
		}
		if origin != file.path {
			return w, fmt.Errorf("%s was moved from %s: a Capacity keeps its file", file.path, origin)
		}
		// The first one that a file had since it was last made. It would end without anybody having released it.
		var owner string
		for _, c := range slices.Backward(j.history) {
			if c.path != file.path {
				continue
			}
			if c.after.content == nil {
				owner = ""
			} else if owner == "" {
				owner = c.after.uid
			}
		}
		if owner != uid {
			return w, fmt.Errorf("%s was the file of another Capacity: remove that one first", file.path)
		}
		if j.command == "refresh" { // it says what is there, whoever may have it
			return w, nil
		}
		return w, j.tree.owns(w.request, j.directory)
	}
	if removed == nil {
		return w, fmt.Errorf("main has no file of %s, and no commit that removed one: nothing is done", uid)
	}
	w.release = true
	w.request, _ = terraform.ReadRequest(j.directory, origin, removed)
	if err := w.request.Identified(j.directory, origin); err != nil {
		return w, fmt.Errorf("%s, which was removed: %w", origin, err)
	}
	if user := j.tree.user(uid, w.request.Kind, w.request.Name); user != "" {
		return w, fmt.Errorf("%s is in use by %s: nothing is removed", w.id(), user)
	}
	return w, nil
}

// errAgain says that main has another wish by now.
var errAgain = errors.New("main has changed")

// again looks at main once more, before something is changed.
func (j *job) again(ctx context.Context, w *wish) error {
	if err := j.fetch(ctx); err != nil {
		return err
	}
	now, err := j.wants(w.request.UID)
	if err != nil {
		return err
	}
	before, _ := json.Marshal(w.request)
	after, _ := json.Marshal(now.request)
	if now.release != w.release || !bytes.Equal(before, after) {
		return errAgain
	}
	w.revision = now.revision
	return nil
}

// result is what an execution or a look found.
type result struct {
	resources []terraform.DocumentResource
	ended     bool
}

// handle does for one Capacity what the command says, and writes its document.
func (j *job) handle(ctx context.Context, uid string) error {
	began := time.Now()
	var w wish
	var r result
	err := errAgain
	for tries := 0; tries < 5 && (errors.Is(err, errAgain) || errors.Is(err, errStale)); tries++ {
		if j.command != "plan" { // which reads main with the merge request in it
			if err = j.fetch(ctx); err != nil {
				return err
			}
		}
		if w, err = j.wants(uid); err == nil {
			fmt.Fprintf(j.log, "\n== %s %s, %s at %s\n", j.command, w.id(), uid, w.revision)
			r, err = j.carry(ctx, &w)
		}
	}
	if err != nil {
		fmt.Fprintf(j.log, "FAILED: %s: %v\n", uid, err)
	}
	if j.command == "plan" || capacity.Lookup(w.request.Kind) == nil || !capacity.ValidName(w.request.Name) {
		return err
	}
	return errors.Join(err, j.write(uid, w, r, began, err))
}

func (j *job) write(uid string, w wish, r result, began time.Time, fault error) error {
	d := terraform.Document{
		Schema: 1, UID: uid, Capacity: w.id(), Module: j.module, Placement: j.placement, Revision: w.revision, Action: j.command,
		Outcome: "succeeded", Ended: r.ended, BeganAt: began.UTC(), EndedAt: time.Now().UTC(), Resources: r.resources,
	}
	if d.Resources == nil {
		d.Resources = []terraform.DocumentResource{}
	}
	if fault != nil {
		message, _, _ := strings.Cut(fault.Error(), "\n")
		d.Outcome, d.Message = "failed", string([]rune(message)[:min(len([]rune(message)), terraform.MaxMessage)])
	}
	content, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if _, err := terraform.ReadDocument(content); err != nil {
		return fmt.Errorf("the document of %s is not one: %w", uid, err)
	}
	if err := os.MkdirAll(j.evidence, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(j.evidence, uid+".json"), content, 0o644)
}

// root finds the root module that a file names. The image has every version that is in use.
func (j *job) root(r terraform.Request) (m root, err error) {
	m.dir = filepath.Join(j.modules, j.place.Provider, r.Kind, fmt.Sprint(r.RootModule()))
	content, err := os.ReadFile(filepath.Join(m.dir, "root.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, fmt.Errorf("the image has no version %d of the root module for a %s", r.RootModule(), r.Kind)
	}
	if err != nil {
		return m, err
	}
	return m, capacity.DecodeStrict(content, &m)
}

// inPlace says whether the file means the place that the pipelines know. Elsewhere, nothing would seem to exist.
func (j *job) inPlace(w *wish) error {
	meant := terraform.Target{}
	if w.request.Target != nil {
		meant = *w.request.Target
	}
	if meant.Account != j.place.Account || meant.Region != j.place.Region {
		return fmt.Errorf("the file means the account %q and the region %q, and the placement %s is %q and %q here", meant.Account, meant.Region, j.placement, j.place.Account, j.place.Region)
	}
	// Whose pods get an access is for the pipelines to say. Those that a2p tells how to use it must be the same.
	if pool, _ := j.place.Workloads["pool"].(string); meant.Audience != "" && w.request.Kind == "access" && !w.release && j.command != "refresh" && !meant.Trusts(pool) {
		return fmt.Errorf("the file is for the pods that present %q, and the placement %s has the pool %q here", meant.Audience, j.placement, pool)
	}
	return nil
}

// backend is where the state of the Capacity is.
func (j *job) backend(ctx context.Context, m root, uid string) (object, error) {
	text := strings.ReplaceAll(string(j.place.Terraform.Backend), "{uid}", uid)
	if text == string(j.place.Terraform.Backend) {
		return nil, errors.New("the backend of the placement has no {uid}: every Capacity would have the same state")
	}
	var backend map[string]struct {
		Namespace string `json:"namespace"`
		Suffix    string `json:"secret_suffix"`
		Bucket    string `json:"bucket"`
		Prefix    string `json:"prefix"`
	}
	if err := json.Unmarshal([]byte(text), &backend); err != nil {
		return nil, fmt.Errorf("the backend of the placement: %w", err)
	}
	// Terraform writes an empty state into these two backends as soon as it is asked for one that does not exist.
	exists, err := true, error(nil)
	if at, kubernetes := backend["kubernetes"]; kubernetes && j.looks() {
		exists, err = j.stateExists(ctx, at.Namespace, "tfstate-default-"+at.Suffix)
	} else if at, google := backend["gcs"]; google && j.looks() {
		exists, err = j.objectExists(ctx, m, at.Bucket, at.Prefix+"/default.tfstate")
	}
	if err != nil {
		return nil, err
	}
	if !exists {
		return object{"local": object{}}, nil
	}
	var o object
	return o, json.Unmarshal([]byte(text), &o)
}

// state is what this program reads of a state.
type state struct {
	Values struct {
		Outputs outputs     `json:"outputs"`
		Root    stateModule `json:"root_module"`
	} `json:"values"`
}

type stateModule struct {
	Resources []struct {
		Address string `json:"address"`
		Mode    string `json:"mode"`
		Tainted bool   `json:"tainted"`
	} `json:"resources"`
	Children []stateModule `json:"child_modules"`
}

const inModule = "module.this."

// addresses are those of what the state holds, in the root module. Tainted is what exists, though making it was
// reported as a failure: Terraform would make another one in its place.
func (m stateModule) addresses() (all, tainted []string) {
	for _, r := range m.Resources {
		if address := strings.TrimPrefix(r.Address, inModule); r.Mode == "managed" {
			all = append(all, address)
			if r.Tainted {
				tainted = append(tainted, address)
			}
		}
	}
	for _, child := range m.Children {
		more, bad := child.addresses()
		all, tainted = append(all, more...), append(tainted, bad...)
	}
	return all, tainted
}

// existing is a resource that the provider has under a name of the root module.
type existing struct {
	ID    string  `json:"id"`
	UID   *string `json:"uid"`
	Owner *string `json:"owner"`
}

func (e existing) of(r terraform.Request) bool {
	return e.UID != nil && e.Owner != nil && *e.UID == r.UID && *e.Owner == r.Owner
}

// find asks the provider, by their names, which resources of the root module exist and whose they are.
func (j *job) find(ctx context.Context, m root, values object) (found map[string]existing, err error) {
	w, done, err := j.workspace()
	if err != nil {
		return nil, err
	}
	defer done()
	config := object{
		"provider": j.place.Terraform.Provider,
		"module":   object{"find": object{"source": filepath.Join(m.dir, "find"), "capacity": "${var.capacity}"}},
		"output":   object{"found": object{"value": "${module.find.found}"}, "account": object{"value": "${module.find.account}"}},
	}
	if err := w.write(config, values, filepath.Join(m.dir, ".terraform.lock.hcl")); err != nil {
		return nil, err
	}
	if err := w.init(ctx); err != nil {
		return nil, err
	}
	p, err := w.plan(ctx, "plan")
	if err != nil {
		return nil, err
	}
	var account string
	if err := errors.Join(p.Values.Outputs.read("account", &account), p.Values.Outputs.read("found", &found)); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, errors.New("the root module does not say what exists")
	}
	if account != j.place.Account {
		return nil, fmt.Errorf("the identity of the job is in the account %q, and the placement %s in %q", account, j.placement, j.place.Account)
	}
	return found, nil
}

// objectExists asks Cloud Storage, with the provider that the root module has.
// shortcut: a plan more for each Capacity that is looked at. List the bucket once for a job when that takes too long.
func (j *job) objectExists(ctx context.Context, m root, bucket, name string) (bool, error) {
	w, done, err := j.workspace()
	if err != nil {
		return false, err
	}
	defer done()
	config := object{
		"provider": j.place.Terraform.Provider,
		"data":     object{"google_storage_bucket_objects": object{"state": object{"bucket": "${var.capacity.bucket}", "prefix": "${var.capacity.name}"}}},
		"output":   object{"names": object{"value": "${data.google_storage_bucket_objects.state.bucket_objects[*].name}"}},
	}
	if err := w.write(config, object{"bucket": bucket, "name": name}, m.lock()); err != nil {
		return false, err
	}
	if err := w.init(ctx); err != nil {
		return false, err
	}
	p, err := w.plan(ctx, "plan")
	if err != nil {
		return false, err
	}
	var names []string
	err = p.Values.Outputs.read("names", &names)
	return slices.Contains(names, name), err
}

func (j *job) workspace() (workspace, func(), error) {
	dir, err := os.MkdirTemp("", "a2p-terraform-")
	return workspace{dir, j.providers, j.jobLimit, j.lockWait, j.log, j.env}, func() { _ = os.RemoveAll(dir) }, err
}

// execution is the work on one Capacity, in one workspace.
type execution struct {
	*job
	wish    *wish
	module  root
	ws      workspace
	backend object
	values  object   // of the variable of the root module
	known   []string // what the state holds
	tainted []string // what of it Terraform would replace
	lost    []string // what is of this Capacity and not in the state
	foreign []string // what has a name of this Capacity and is not of it
	gone    []string // what holds data, is in the state, and is not in the account
	imports []object
	ending  bool // a release has begun, and what the state lacks can be what it removed
}

// carry brings one Capacity to what main says, or looks at it, and says what is there afterwards.
func (j *job) carry(ctx context.Context, w *wish) (r result, err error) {
	x := &execution{job: j, wish: w}
	if err := j.inPlace(w); err != nil {
		return r, err
	}
	if x.module, err = j.root(w.request); err != nil {
		return r, err
	}
	if x.backend, err = j.backend(ctx, x.module, w.request.UID); err != nil {
		return r, err
	}
	x.values = object{
		"uid": w.request.UID, "owner": w.request.Owner, "kind": w.request.Kind, "name": w.request.Name,
		"resource_name": capacity.Lookup(w.request.Kind).ResourceName(w.request.Name),
		"placement":     j.placement, "account": j.place.Account, "region": j.place.Region,
		"parameters": w.request.Parameters, "settings": w.request.Settings, "releasing": false,
		"service_uid": w.request.ServiceUID, "workloads": j.place.Workloads,
	}
	ws, done, err := j.workspace()
	if err != nil {
		return r, err
	}
	defer done()
	x.ws = ws
	if ended, err := x.open(ctx); err != nil || ended {
		return result{ended: ended}, err
	}
	if err := x.look(ctx); err != nil {
		return r, err
	}
	if w.release {
		return x.remove(ctx)
	}
	return x.bring(ctx)
}

// configure writes the configuration: the root module, or what is left of a Capacity that is released. Terraform
// evaluates it, so it has nothing of the request but the id and the number of the root module's version.
func (x *execution) configure(whole bool, more object) error {
	out := object{"capacity": object{"value": "${var.capacity.kind}.${var.capacity.name} ${var.capacity.owner}"}}
	c := object{"terraform": object{"backend": x.backend}, "provider": x.place.Terraform.Provider, "output": out}
	if whole {
		c["module"] = object{"this": object{"source": x.module.dir, "capacity": "${var.capacity}"}}
		out["health"] = object{"value": "${module.this.health}"}
		if x.imports != nil {
			c["import"] = x.imports
		}
	}
	for name, value := range more {
		if name == "ended" || name == "ending" {
			out[name] = value
		} else {
			c[name] = value
		}
	}
	return x.ws.write(c, x.values, x.module.lock())
}

func (m root) lock() string { return filepath.Join(m.dir, ".terraform.lock.hcl") }

// open reads the state, and says whether the Capacity has ended.
func (x *execution) open(ctx context.Context) (ended bool, err error) {
	if err := x.configure(true, nil); err != nil {
		return false, err
	}
	if err := x.ws.init(ctx); err != nil {
		return false, err
	}
	var s state
	if err := x.ws.show(ctx, &s); err != nil {
		return false, err
	}
	var of string
	if err := errors.Join(s.Values.Outputs.read("capacity", &of), s.Values.Outputs.read("ended", &ended), s.Values.Outputs.read("ending", &x.ending)); err != nil {
		return false, err
	}
	x.known, x.tainted = s.Values.Root.addresses()
	switch {
	case of != "" && of != x.wish.identity():
		return false, errors.New("the state of this uid belongs to another Capacity")
	case ended && !x.wish.release:
		return false, fmt.Errorf("%s has ended, and does not come back: it needs a new request", x.wish.id())
	case ended:
		fmt.Fprintln(x.log, "It has ended.")
	}
	return ended, nil
}

// look compares what the provider has under the names of the Capacity with its state.
func (x *execution) look(ctx context.Context) error {
	found, err := x.find(ctx, x.module, x.values)
	if err != nil {
		return err
	}
	x.lost, x.foreign, x.gone, x.imports = nil, nil, nil, nil
	// Terraform reads by the name alone, and that can be somebody else's by now.
	for _, address := range x.module.Data {
		if _, ok := found[address]; !ok && slices.Contains(x.known, address) {
			fmt.Fprintf(x.log, "%s is in the state, and no longer exists here.\n", address)
			x.gone = append(x.gone, address)
		}
	}
	for _, address := range slices.Sorted(maps.Keys(found)) {
		switch ours, inState := found[address].of(x.wish.request), slices.Contains(x.known, address); {
		case ours && !inState:
			fmt.Fprintf(x.log, "%s exists and is not in the state: it is taken over.\n", address)
			x.lost = append(x.lost, address)
			x.imports = append(x.imports, object{"to": inModule + address, "id": found[address].ID})
		case ours:
		case x.wish.release && !inState:
			fmt.Fprintf(x.log, "%s has the name of one of its resources and is not of this Capacity: it stays.\n", address)
		case x.command == "refresh":
			x.foreign = append(x.foreign, address)
		default:
			return fmt.Errorf("%s exists and is not of this Capacity: nothing is changed", address)
		}
	}
	return nil
}

// plan prints what will be done, for a person.
func (x *execution) plan(ctx context.Context, args ...string) (p planned, err error) {
	if p, err = x.ws.plan(ctx, "plan", args...); err != nil {
		return p, err
	}
	text, err := x.ws.run(ctx, "show", "-no-color", "plan")
	fmt.Fprintf(x.log, "%s", text)
	return p, err
}

// bring makes what the file says.
func (x *execution) bring(ctx context.Context) (r result, err error) {
	if err := x.configure(true, nil); err != nil {
		return r, err
	}
	for _, address := range x.tainted {
		// What holds data is made once: the plan says what it lacks.
		if slices.Contains(x.module.Data, address) && !x.looks() {
			if _, err := x.ws.locked(ctx, nil, "untaint", inModule+address); err != nil {
				return r, err
			}
		}
	}
	p, err := x.plan(ctx)
	if err != nil {
		return r, err
	}
	r.resources = x.compare(p)
	if x.command == "refresh" {
		return r, nil
	}
	if err := x.keeps(p); err != nil || x.command == "plan" {
		return r, err
	}
	if err = x.apply(ctx); errors.Is(err, errStale) || errors.Is(err, errAgain) {
		return r, err
	}
	return x.after(ctx, err)
}

// apply does what was planned, if that is still what main says once the lock is there.
func (x *execution) apply(ctx context.Context) error {
	look := func() error { return x.again(ctx, x.wish) }
	if err := look(); err != nil {
		return err
	}
	return x.ws.apply(ctx, "plan", look)
}

// after says what is there once Terraform has applied, whether it succeeded or not.
func (x *execution) after(ctx context.Context, applied error) (r result, err error) {
	p, err := x.ws.plan(ctx, "after")
	if err != nil {
		return r, errors.Join(applied, err)
	}
	return result{resources: x.compare(p)}, applied
}

// keeps refuses a plan that would end what holds data, or make an empty one in its place.
func (x *execution) keeps(p planned) error {
	for _, c := range p.Changes {
		unmarked := x.command == "plan" && c.Reason == "replace_because_tainted" // as apply does it before it plans
		if !slices.Contains(x.module.Data, c.Type+"."+c.Name) || unmarked {
			continue
		}
		if slices.Contains(c.Change.Actions, "delete") {
			return fmt.Errorf("%s holds data, and this would remove it: that needs a release and a new request", c.Type+"."+c.Name)
		}
		if slices.Contains(c.Change.Actions, "create") && (x.ending || slices.Contains(x.known, strings.TrimPrefix(c.Address, inModule))) {
			return fmt.Errorf("%s held data and was deleted: it is not made again, that needs a release and a new request", c.Type+"."+c.Name)
		}
		if slices.Contains(x.gone, strings.TrimPrefix(c.Address, inModule)) {
			return fmt.Errorf("%s was deleted, and somebody else has one of its name: it needs a release and a new request", c.Type+"."+c.Name)
		}
	}
	return nil
}

// compare is the evidence in a plan: what differs would have to be changed.
func (x *execution) compare(p planned) []terraform.DocumentResource {
	health := map[string]string{}
	_ = p.Values.Outputs.read("health", &health) // unknown while something is missing
	all := []terraform.DocumentResource{}
	for _, c := range p.Changes {
		address, actions := strings.TrimPrefix(c.Address, inModule), c.Change.Actions
		if c.Mode != "managed" || slices.Contains(actions, "forget") {
			continue
		}
		r := terraform.DocumentResource{Type: c.Type, Name: c.Name, State: capacity.Different, Health: "working"}
		switch {
		case slices.Contains(x.foreign, address):
		case slices.Equal(actions, []string{"no-op"}):
			r.State = capacity.Matching
		case slices.Equal(actions, []string{"create"}):
			r.State, r.Health = capacity.Absent, ""
		}
		if r.State != capacity.Absent && slices.Contains(x.gone, address) {
			r.State = capacity.Different
		}
		if said := health[address]; said != "" && r.State != capacity.Absent {
			r.Health = said
		}
		all = append(all, r)
	}
	return all
}

// remove ends the Capacity, and says so once nothing of it is left.
func (x *execution) remove(ctx context.Context) (r result, err error) {
	if x.command == "plan" {
		fmt.Fprintf(x.log, "%s will be released. %s\n", x.wish.id(), x.module.Loss)
	} else {
		for tries := 1; len(x.gone) > 0 && tries < 5; tries++ { // what is let go must not be what a list lacks for a moment
			if err := x.pause(ctx); err != nil {
				return r, err
			}
			if err := x.look(ctx); err != nil {
				return r, err
			}
		}
		if err := x.settle(ctx); err != nil {
			return r, err
		}
	}
	var forget []object
	for _, address := range slices.Concat(x.module.Forget, x.gone) { // what has the name of the latter is not ours to remove
		forget = append(forget, object{"from": inModule + address, "lifecycle": object{"destroy": false}})
	}
	rest := object{"ending": object{"value": true}}
	if forget != nil {
		rest["removed"] = forget
	}
	if err := x.configure(false, rest); err != nil {
		return r, err
	}
	p, err := x.plan(ctx)
	if err != nil || x.command == "plan" {
		return r, err
	}
	if err := x.apply(ctx); errors.Is(err, errStale) || errors.Is(err, errAgain) {
		return result{resources: x.compare(p)}, err
	} else if err != nil {
		return x.after(ctx, err)
	}
	// Nothing in the state is no proof: the provider is asked for what has the names.
	x.known = nil
	for tries := 1; ; tries++ {
		if err := x.look(ctx); err != nil {
			return r, err
		}
		if len(x.lost) == 0 {
			break
		}
		if tries == 5 {
			return r, fmt.Errorf("%s still exists", strings.Join(x.lost, ", "))
		}
		if err := x.pause(ctx); err != nil {
			return r, err
		}
	}
	if err := x.configure(false, object{"ended": object{"value": true}}); err != nil {
		return r, err
	}
	if _, err := x.ws.plan(ctx, "end"); err != nil {
		return r, err
	}
	if err := x.ws.apply(ctx, "end", nil); err != nil {
		return r, err
	}
	return result{ended: true}, nil
}

// pause waits because the list of a cloud can be some seconds late: ten, of the ten minutes that a lock is waited for.
func (x *execution) pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(x.lockWait / 60):
		return nil
	}
}

// settle takes over what the state lacks and takes off the locks, so that the next step can remove everything.
func (x *execution) settle(ctx context.Context) error {
	x.values["releasing"] = x.module.Prepare
	if len(x.lost) == 0 && (!x.module.Prepare || len(x.known) == 0) {
		return nil
	}
	if err := x.configure(true, nil); err != nil {
		return err
	}
	settled := x.lost
	if x.module.Prepare {
		settled = slices.Concat(x.known, x.lost)
	}
	settled = slices.DeleteFunc(settled, func(address string) bool { return slices.Contains(x.gone, address) })
	var targets []string
	for _, address := range settled {
		targets = append(targets, "-target="+inModule+address)
	}
	p, err := x.plan(ctx, targets...)
	if err != nil {
		return err
	}
	for _, c := range p.Changes {
		if c.Mode == "managed" && (slices.Contains(c.Change.Actions, "create") || slices.Contains(c.Change.Actions, "delete")) {
			return fmt.Errorf("%s.%s would be made or removed before the release", c.Type, c.Name)
		}
	}
	return x.apply(ctx)
}
