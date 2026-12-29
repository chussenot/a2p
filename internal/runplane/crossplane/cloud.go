package crossplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
)

const (
	expiry   = "expire_noncurrent_days"
	storages = "object-storage" // the kind that an access of these modules is for
)

// cloud is what the modules for a cloud have in common: a Capacity is an Application of Argo CD, whose chart has the
// managed resources of Crossplane (ADR-0021). What the cloud has is what its provider last read there: a2p has no
// identity in it.
type cloud struct {
	commits  runplane.Commits
	module   string
	provider string                       // as a placement has it
	name     string                       // in a message
	days     map[string][2]int            // the settings of a storage, with the least and the most
	where    func(runplane.Look) []string // the words that say to an agent where its Capacity is
}

func (c cloud) Describe() runplane.Description {
	return runplane.Description{
		Name: c.module, Contract: 4, Format: 2, Engine: "crossplane", Applied: "argocd", Available: "crossplane",
		Providers: map[string][]string{storages: {c.provider}, "access": {c.provider}},
	}
}

func (c cloud) File(o runplane.Order) string {
	return path.Join(runplane.Root, c.module, o.Placement.Name, o.Kind.Name, o.Name+".json")
}

func (c cloud) checkSettings(kind string, s capacity.Parameters) (faults []error) {
	var days map[string][2]int
	if kind == storages {
		days = c.days
	}
	for _, setting := range slices.Sorted(maps.Keys(s)) {
		if _, known := days[setting]; !known {
			faults = append(faults, fmt.Errorf("the module %s has no setting %s for the kind %s", c.module, setting, kind))
		}
	}
	for _, setting := range slices.Sorted(maps.Keys(days)) {
		if n, _ := s[setting].(int); n < days[setting][0] || n > days[setting][1] {
			faults = append(faults, fmt.Errorf("the setting %s must be a number of days from %d to %d", setting, days[setting][0], days[setting][1]))
		}
	}
	return faults
}

// storageValues are those that a2p gives the chart of a storage in every cloud.
type storageValues struct {
	UID                  string `json:"uid"`
	Name                 string `json:"name"`
	Owner                string `json:"owner"`
	Plan                 string `json:"plan"`
	Placement            string `json:"placement"`
	Account              string `json:"account"`
	Region               string `json:"region"`
	ExpireNoncurrentDays int    `json:"expireNoncurrentDays"`
}

// accessValues are those that a2p gives the chart of an access in every cloud.
type accessValues struct {
	UID            string `json:"uid"`
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Placement      string `json:"placement"`
	Account        string `json:"account"`
	Service        string `json:"service"`    // the name of a storage
	ServiceUID     string `json:"serviceUid"` // and its id: another one can have the name later
	Namespace      string `json:"namespace"`
	ServiceAccount string `json:"serviceAccount"`
	Role           string `json:"role"`
}

func storageOf(o runplane.Order) storageValues {
	v := storageValues{UID: o.UID, Name: o.Name, Owner: o.Owner, Placement: o.Placement.Name, Account: o.Placement.Account, Region: o.Placement.Region}
	v.Plan, _ = o.Parameters["plan"].(string)
	if o.Settings != nil {
		v.ExpireNoncurrentDays, _ = o.Settings.Offering[expiry].(int)
	}
	return v
}

func accessOf(o runplane.Order) accessValues {
	v := accessValues{UID: o.UID, Name: o.Name, Owner: o.Owner, Placement: o.Placement.Name, Account: o.Placement.Account}
	service, _ := o.Parameters["service"].(string)
	_, v.Service = capacity.ParseID(service)
	v.Namespace, _ = o.Parameters["namespace"].(string)
	v.ServiceAccount, _ = o.Parameters["service_account"].(string)
	v.Role, _ = o.Parameters["role"].(string)
	if o.Settings != nil {
		v.ServiceUID = o.Settings.Service
	}
	return v
}

func (v accessValues) parameters() capacity.Parameters {
	return capacity.Parameters{"service": capacity.ID(storages, v.Service), "namespace": v.Namespace, "service_account": v.ServiceAccount, "role": v.Role}
}

// check says what is wrong with the ids and the settings that a file has.
func (c cloud) check(o runplane.Order) error {
	faults := c.checkSettings(o.Kind.Name, o.Settings.Offering)
	if runplane.NameInCloud(o, o.UID) == "" {
		faults = append(faults, errors.New("the file has no id of a Capacity"))
	}
	if o.Kind.Name == "access" && runplane.NameInCloud(o, o.Settings.Service) == "" {
		faults = append(faults, errors.New("the file has no id of the storage"))
	}
	return errors.Join(faults...)
}

// observe is what became of a Capacity, whose file has this content. All but the first of its managed resources need
// the first.
func (c cloud) observe(ctx context.Context, l runplane.Look, content []byte, all []wanted) (runplane.Evidence, error) {
	if l.Accepted == "" || l.UID == "" { // nothing was made, or nobody knows whose file was here, which has names of its own
		return runplane.Evidence{Resources: []capacity.Resource{}}, nil
	}
	s := runplane.NewSight(l)
	e, done, err := argocd.ObserveChart(ctx, s, c.commits, content)
	if err != nil {
		return e, err
	}
	e.Message, e.Resources[0].Message = c.withoutPlace(s, e.Message), c.withoutPlace(s, e.Resources[0].Message)
	refusal, unmade := "", false
	for i, w := range all {
		var live managed
		r := s.Resource(ctx, w.kind, w.name, w.path(l.Order), &live, func() bool { return live.says(w) })
		if w.is == nil && r.State == capacity.Absent {
			continue
		}
		switch {
		case r.State == capacity.Matching:
			r.Health, r.Message = live.health(w, c.name)
			if first := e.Resources[len(e.Resources)-i:]; i > 0 && r.Health == capacity.Broken && (first[0].State != capacity.Matching || first[0].Health != capacity.Working) {
				r.Health, r.Message = capacity.Pending, "It waits for the "+first[0].Kind+"." // its own error says only that this is not there
			} else if i == 0 && r.Health == capacity.Working {
				// Not before: a creation that the cloud refuses has a time too. None when it took over what was there.
				e.Made = live.Metadata.Annotations["crossplane.io/external-create-succeeded"]
			}
			if w.on != nil && r.Health == capacity.Working {
				c.stillOn(ctx, s, *w.on, &r)
			}
		case r.State == capacity.Different && live.Metadata.DeletionTimestamp != "":
			if message, refused := live.refused(); refused && refusal == "" {
				refusal = message
			}
		}
		// What must go is on its way, unless the cloud refuses: then it stays.
		unmade = unmade || r.State == capacity.Absent || w.is == nil && refusal == ""
		r.Message = c.withoutPlace(s, r.Message)
		e.Resources = append(e.Resources, r)
	}
	// The delivery is half of an execution: the Application makes the rest, after a job that can wait for the cloud.
	if application := e.Resources[0]; l.OnMain && e.Execution == capacity.Executed && application.State == capacity.Matching && unmade && !done {
		switch application.Health {
		case capacity.Pending:
			e.Execution, e.Message = capacity.Executing, application.Message
		case capacity.Broken:
			e.Execution, e.Message = capacity.NotExecuted, application.Message
		}
	}
	switch {
	case l.OnMain && l.Kind.Name == "access":
		e.Resources = append(e.Resources, s.Granted(ctx))
	case !l.OnMain && e.Execution == capacity.Executed:
		if slices.ContainsFunc(e.Resources, func(r capacity.Resource) bool { return r.State != capacity.Absent }) {
			if refusal != "" { // Argo CD did its part, and the cloud does not do its own
				e.Execution, e.Message = capacity.NotExecuted, c.withoutPlace(s, refusal)
			}
		} else {
			c.proven(ctx, s, &e)
		}
	}
	return e, nil
}

// stillOn looks at what a resource that works is about: that can have gone since, and somebody else have made one of its name.
func (c cloud) stillOn(ctx context.Context, s *runplane.Sight, on wanted, r *capacity.Resource) {
	var live managed
	switch found := s.Resource(ctx, on.kind, on.name, on.path(s.Order), &live, func() bool { return true }); found.State {
	case capacity.Unread:
		r.State, r.Err, r.Message = found.State, found.Err, found.Message
	case capacity.Absent:
		r.Health, r.Message = capacity.Pending, "The "+on.kind+" of its service is not there."
	default:
		if instead := on.other(live.Status.AtProvider); instead != "" {
			r.Health, r.Message = capacity.Broken, c.name+" has the "+on.kind+" of its service "+instead+"."
		}
	}
}

// proven is about a Capacity of which nothing is there. A cluster that was built again has nothing either, so that
// proves no end: the ConfigMap does which the jobs of the chart write (platform/object-storage-aws/files/record.sh).
func (c cloud) proven(ctx context.Context, s *runplane.Sight, e *runplane.Evidence) {
	var record struct {
		Data map[string]string `json:"data"`
	}
	name := "a2p-" + s.UID
	r := s.Resource(ctx, "ConfigMap", name, "/api/v1/namespaces/a2p-jobs-"+s.Placement.Name+"/configmaps/"+name, &record, func() bool { return false })
	theirs := record.Data["kind"] == s.Kind.Name && record.Data["name"] == s.Name
	switch {
	case r.State == capacity.Unread:
		e.Resources = append(e.Resources, r)
		return
	case theirs && record.Data["state"] == "ended":
		return
	case theirs && record.Data["refused"] != "":
		e.Message = c.withoutPlace(s, record.Data["refused"])
	case theirs:
		e.Message = "The cluster has no proof that " + c.name + " removed it. The platform has to look."
	default:
		e.Message = "This cluster never had it whole, so nothing says that " + c.name + " removed it. The platform has to put its file back, or look."
	}
	e.Execution = capacity.NotExecuted
	e.Resources[1].State = capacity.Different // the bucket, the role or the grant: nobody has said that it is gone
}

// withoutPlace keeps from an agent where its Capacity is: that is for the log.
func (c cloud) withoutPlace(s *runplane.Sight, message string) string {
	if !slices.ContainsFunc(c.where(s.Look), func(word string) bool { return word != "" && strings.Contains(message, word) }) {
		return message
	}
	s.Log.Warn("crossplane", "capacity", capacity.ID(s.Kind.Name, s.Name), "message", message)
	return "Crossplane: " + runplane.InsteadOf(message)
}

// wanted is one managed resource of a chart. It looks for what carries a promise: the rest is Argo CD's to compare.
type wanted struct {
	kind, api string // api is the group and the version
	name      string
	external  string                            // the name in the cloud, empty when another field says it
	is        func(have json.RawMessage) bool   // nil for one that must not be there
	other     func(read json.RawMessage) string // says what the cloud has instead under this name, nil when nothing tells
	on        *wanted                           // what another Capacity made and this one is about, when its name does not say whose it is
}

// plurals are those of the kinds that do not just get an s.
var plurals = map[string]string{"BucketOwnershipControls": "bucketownershipcontrols", "RolePolicy": "rolepolicies"}

func (w wanted) path(o runplane.Order) string {
	plural, special := plurals[w.kind]
	if !special {
		plural = strings.ToLower(w.kind) + "s"
	}
	return "/apis/" + w.api + "/namespaces/a2p-place-" + o.Placement.Name + "/" + plural + "/" + w.name
}

// has says whether what a managed resource asks for, or has in the cloud, holds all that is wanted. What it has besides is a
// default of Crossplane or of the cloud.
func has[T any](want T) func(json.RawMessage) bool {
	return func(have json.RawMessage) bool {
		var got T
		return json.Unmarshal(have, &got) == nil && reflect.DeepEqual(got, want)
	}
}

// managed is what the module looks at in a managed resource.
type managed struct {
	Metadata struct {
		Annotations       map[string]string `json:"annotations"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
		Generation        int64             `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		ForProvider json.RawMessage `json:"forProvider"`
	} `json:"spec"`
	Status struct {
		AtProvider json.RawMessage    `json:"atProvider"` // what the provider last read in the cloud
		Conditions []managedCondition `json:"conditions"`
	} `json:"status"`
}

type managedCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Message            string `json:"message"`
	ObservedGeneration int64  `json:"observedGeneration"` // 0 after an operation in the background, and then for ever
}

// says is whether the object asks for what is wanted.
func (m managed) says(w wanted) bool {
	return w.is != nil && m.Metadata.DeletionTimestamp == "" && w.is(m.Spec.ForProvider) &&
		(w.external == "" || m.Metadata.Annotations["crossplane.io/external-name"] == w.external)
}

// condition is the status of one that is about the object as it is now, empty when there is none.
func (m managed) condition(name string) (status, message string) {
	for _, c := range m.Status.Conditions {
		if c.Type == name && (c.ObservedGeneration == 0 || c.ObservedGeneration == m.Metadata.Generation) {
			return c.Status, c.Message
		}
	}
	return "", ""
}

// refused is the error of the last reconciliation, if it had one.
func (m managed) refused() (string, bool) {
	status, message := m.condition("Synced")
	return "Crossplane: " + message, status == "False"
}

// health applies the table of the design of run-crossplane-on-aws to an object that asks for what is wanted.
func (m managed) health(w wanted, cloud string) (capacity.Health, string) {
	if m.Metadata.Annotations["crossplane.io/paused"] == "true" {
		return capacity.Broken, "Crossplane does not look after it: it was paused by the platform."
	}
	if message, refused := m.refused(); refused {
		return capacity.Broken, message
	}
	if w.other != nil {
		if instead := w.other(m.Status.AtProvider); instead != "" {
			return capacity.Broken, cloud + " has this " + w.kind + " " + instead + "."
		}
	}
	synced, _ := m.condition("Synced")
	ready, _ := m.condition("Ready")
	switch {
	case synced != "True" || ready != "True":
		return capacity.Pending, "Crossplane has not reported the " + w.kind + " as ready yet."
	case !w.is(m.Status.AtProvider):
		return capacity.Pending, "Crossplane has not read the " + w.kind + " in " + cloud + " as it is on main yet."
	}
	return capacity.Working, ""
}
