package argocd

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// place is what a placement says to this module, in its member argocd: where the charts are read from, and
// the project that limits what they install. Files of format 1 have that of the code.
type place struct {
	Project    string `json:"project"`
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
}

var ofTheCode = place{Project: "default", Repository: "http://gitlab.gitlab.svc/root/a2p.git", Revision: "main"}

var placeForms = map[string]*regexp.Regexp{
	"project":    regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`),
	"repository": regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9._-]+)+$`), // without a credential
	"revision":   regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`),
}

// check looks at the form only. A file can name a branch, from before a configuration had to name a commit.
func (p place) check() (faults []error) {
	for _, name := range slices.Sorted(maps.Keys(placeForms)) {
		if value := map[string]string{"project": p.Project, "repository": p.Repository, "revision": p.Revision}[name]; !placeForms[name].MatchString(value) {
			faults = append(faults, fmt.Errorf("%s has not the form of one: %q", name, value))
		}
	}
	return faults
}

// placeOf reads what was decided for a Capacity. For one in Local, a former configuration need not have said anything.
func placeOf(s *capacity.Settings) (p place, err error) {
	if s == nil {
		return p, errors.New("a file of format 2 needs the settings that were decided")
	}
	if s.Placement == nil {
		return ofTheCode, nil
	}
	return p, capacity.DecodeStrict(s.Placement, &p)
}

// limits are those of the settings of an offering, so that a typing error is found at the start. What a
// service really needs is for the operator to know.
var limits = map[string]struct{ least, most int }{
	"memory_mib":      {32, 131072},
	"storage_mib":     {64, 1048576},
	"max_connections": {10, 1000},
}

// settingsOf are the names of the settings of a kind: what its plans in the code have. An attachment has none.
func settingsOf(k *capacity.Kind) (names []string) {
	if len(k.Plans) == 0 {
		return nil
	}
	names = []string{"memory_mib", "storage_mib"}
	if k.Plans[0].MaxConnections > 0 {
		names = append(names, "max_connections")
	}
	return names
}

func (module) CheckOffering(o capacity.Offering, places []capacity.Placement) (faults []error) {
	known := settingsOf(capacity.Lookup(o.Kind))
	for _, name := range slices.Sorted(maps.Keys(o.Settings)) {
		if !slices.Contains(known, name) {
			faults = append(faults, fmt.Errorf("the module argocd has no setting %s for a %s", name, o.Kind))
		}
	}
	for _, name := range known {
		if v, whole := o.Settings[name].(int); !whole || v < limits[name].least || v > limits[name].most {
			faults = append(faults, fmt.Errorf("the setting %s must be a whole number from %d to %d", name, limits[name].least, limits[name].most))
		}
	}
	return append(faults, CheckPlaces("argocd", places)...)
}

// CheckPlaces says what is wrong with the member of a module in each placement. Local need not have one.
func CheckPlaces(module string, places []capacity.Placement) (faults []error) {
	for _, placed := range places {
		said := placed.Modules[module]
		p, err := place{}, errors.New("there is none")
		if said != nil {
			p, err = placeOf(&capacity.Settings{Placement: said})
		}
		reasons := p.check()
		if len(reasons) == 0 && !commitPattern.MatchString(p.Revision) {
			// A branch would give each Capacity the newest chart at once, and nothing would say which one it had.
			reasons = []error{fmt.Errorf("revision must be a commit, with its 40 digits: %q", p.Revision)}
		}
		if err != nil {
			reasons = []error{err}
		}
		for _, reason := range reasons {
			faults = append(faults, fmt.Errorf("the member %s of the placement %s: %w", module, placed.Name, reason))
		}
	}
	return faults
}

var uidPattern = regexp.MustCompile(`^cap-[0-9a-f]{32}$`)

// decided completes an order with what a file of format 2 says that a2p had decided. The configuration can be
// another one by now: only the form is checked.
func decided(o runplane.Order, a application, uid, service string, v chartValues) (runplane.Order, error) {
	p := place{a.Spec.Project, a.Spec.Source.RepoURL, a.Spec.Source.TargetRevision}
	faults := p.check()
	if !uidPattern.MatchString(uid) || o.Kind == capacity.Attachment && !uidPattern.MatchString(service) {
		faults = append(faults, errors.New("the file has no id of a Capacity where one belongs"))
	}
	s := &capacity.Settings{Service: service}
	s.Placement, _ = json.Marshal(p) // strings: it cannot fail
	for _, name := range settingsOf(o.Kind) {
		value := map[string]int{"memory_mib": v.MemoryMiB, "storage_mib": v.StorageMiB, "max_connections": v.MaxConnections}[name]
		if value < 1 {
			faults = append(faults, fmt.Errorf("the file has no %s", name))
		}
		if s.Offering == nil {
			s.Offering = capacity.Parameters{}
		}
		s.Offering[name] = value
	}
	o.UID, o.Settings = uid, s
	return o, errors.Join(faults...)
}
