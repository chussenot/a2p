package capacity

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// planName is the parameter whose values an operator can add to.
const planName = "plan"

// Offering is one way to get a kind (ADR-0019): one of its plans, or the kind itself when it has none,
// with the module that makes it and the places it can be made in.
type Offering struct {
	Kind        string     `json:"kind"`
	Plan        string     `json:"plan"`
	Module      string     `json:"module"`
	Placements  []string   `json:"placements"` // the preferred one first
	Description string     `json:"description"`
	Settings    Parameters `json:"settings"` // for the module, which knows them
	// Declared says that it is from the configuration, not from the code.
	Declared bool `json:"-"`
}

func (o Offering) String() string { return "offering " + strings.TrimSuffix(o.Kind+"."+o.Plan, ".") }

// Settings are what a2p decided about a Capacity beside its parameters. They are recorded when a request is
// accepted and written into the file, from which a change takes them: a configuration that changes meanwhile
// changes no Capacity. What the code offers has none.
type Settings struct {
	Offering Parameters `json:"offering,omitempty"`
	// Placement is what the placement says to the module, which alone reads it.
	Placement jsontext.Value `json:"placement,omitempty"`
	// Service is the id of the Capacity that an attachment names: another one can have the name later.
	Service string `json:"service,omitempty"`
}

// Offers are all the ways to get something: the plans of the code, in Local, and what an operator
// declared.
type Offers struct {
	Placements map[string]Placement
	Offerings  []Offering
}

// NewOffers adds what the configuration declares to what the code has, which the module of each kind
// makes. It fails with every fault at once, each on a line. What only a module can judge is not looked at.
func NewOffers(module func(kind string) string, placements []Placement, declared []Offering) (*Offers, error) {
	o := &Offers{Placements: map[string]Placement{}}
	var faults []error
	fail := func(format string, args ...any) { faults = append(faults, fmt.Errorf(format, args...)) }

	for _, p := range placements {
		if _, twice := o.Placements[p.Name]; twice {
			fail("placement %q is declared twice", p.Name)
		}
		o.Placements[p.Name] = p
		faults = append(faults, p.check()...)
	}
	if _, ok := o.Placements[Local]; !ok {
		o.Placements[Local] = Placement{Name: Local, Provider: "kubernetes", Environment: Local}
	}
	for i, d := range declared {
		d.Declared = true
		k := Lookup(d.Kind)
		if k == nil {
			fail("%s: there is no such kind", d)
			continue
		}
		plans := k.plans()
		switch {
		case plans == nil && d.Plan != "":
			fail("%s: %s has no plans", d, d.Kind)
		case plans != nil && !wordPattern.MatchString(d.Plan):
			fail("%s: plan must have 1 to 32 lower-case letters, digits and hyphens, start with a letter and not end with a hyphen", d)
		case slices.Contains(plans, d.Plan):
			fail("%s: this plan is in the code of a2p, which nobody can change", d)
		case plans != nil && d.Description == "":
			fail("%s has no description, which is what an agent reads", d)
		}
		if len(d.Placements) == 0 {
			fail("%s has no placements", d)
		}
		for j, name := range d.Placements {
			if _, ok := o.Placements[name]; !ok {
				fail("%s: there is no placement %q", d, name)
			}
			if slices.Contains(d.Placements[:j], name) {
				fail("%s names the placement %s twice", d, name)
			}
		}
		for name, value := range d.Settings {
			if s, ok := value.(string); ok && utf8.RuneCountInString(s) > 64 {
				fail("%s: the setting %s has more than 64 characters", d, name)
			}
		}
		for _, other := range declared[:i] {
			same := other.Kind == d.Kind && other.Plan == d.Plan
			if same && k.Connects() {
				same = other.Module == d.Module && slices.ContainsFunc(d.Placements, func(name string) bool { return slices.Contains(other.Placements, name) })
			}
			if same {
				fail("%s is declared twice", d)
			}
		}
		o.Offerings = append(o.Offerings, d)
	}
	o.Offerings = append(o.ofTheCode(module), o.Offerings...)
	for _, offering := range o.Offerings {
		connector := Lookup(Lookup(offering.Kind).ConnectsBy)
		if connector == nil {
			continue
		}
		for _, name := range offering.Placements {
			_, exists := o.Placements[name]
			if _, usable := o.At(connector, offering.Module, name); exists && !usable {
				fail("%s: %s could be made in %s and not be used, for nothing offers an %s there", offering, offering.Kind, name, connector.Name)
			}
		}
	}
	return o, errors.Join(faults...)
}

// ofTheCode are the offerings that nobody declares: every plan, and every kind without plans unless a
// declared one takes its place.
func (o *Offers) ofTheCode(module func(kind string) string) (all []Offering) {
	for _, k := range kinds {
		if k.Declared {
			continue
		}
		offering := Offering{Kind: k.Name, Module: module(k.Name), Placements: []string{Local}}
		for _, plan := range k.plans() {
			offering.Plan = plan
			all = append(all, offering)
		}
		replaced := slices.ContainsFunc(o.Offerings, func(d Offering) bool {
			return d.Kind == k.Name && (!k.Connects() || slices.Contains(d.Placements, Local))
		})
		if k.plans() == nil && !replaced {
			all = append(all, offering)
		}
	}
	return all
}

// plans are the names of those that the code has, and nil for a kind without plans.
func (k *Kind) plans() []string {
	for _, p := range k.Parameters {
		if p.Name == planName {
			return append([]string{}, p.Values...)
		}
	}
	return nil
}

// Plans are those that the configuration adds to a kind.
func (o *Offers) Plans(k *Kind) (names []string) {
	for _, offering := range o.Offerings {
		if offering.Kind == k.Name && offering.Declared && offering.Plan != "" {
			names = append(names, offering.Plan)
		}
	}
	return names
}

// Choose returns the offering of what an agent asks for, and the first of its placements that the
// policy lists. There is no other criterion. It returns false when the policy opens none.
func (o *Offers) Choose(k *Kind, plan string, policy *Policy) (Offering, Placement, bool) {
	for _, offering := range o.Offerings {
		if offering.Kind != k.Name || offering.Plan != plan {
			continue
		}
		if placement, open := o.open(offering, policy); open {
			return offering, placement, true
		}
	}
	return Offering{}, Placement{}, false
}

// open returns the first placement in which an agent with this policy can have an offering.
func (o *Offers) open(offering Offering, policy *Policy) (Placement, bool) {
	limits, named := policy.Kinds[offering.Kind]
	allowed, listed := limits.Values[planName]
	if !named || offering.Plan != "" && !slices.Contains(allowed, offering.Plan) && (listed || offering.Declared) {
		return Placement{}, false
	}
	for _, name := range offering.Placements {
		if slices.Contains(policy.Opened(), name) {
			return o.Placements[name], true
		}
	}
	return Placement{}, false
}

// At returns the offering of a kind that connects, for a service that this module made in this placement: it is
// made there too. An access is made by the same module, and an attachment by the one that makes them all.
func (o *Offers) At(k *Kind, module, placement string) (Offering, bool) {
	i := slices.IndexFunc(o.Offerings, func(d Offering) bool {
		return d.Kind == k.Name && (k != access || d.Module == module) && slices.Contains(d.Placements, placement)
	})
	if i < 0 {
		return Offering{}, false
	}
	return o.Offerings[i], true
}

// Parameters are those of a kind as an agent with this policy reads them. It returns false when the
// agent can get nothing of this kind.
func (o *Offers) Parameters(k *Kind, policy *Policy) ([]Parameter, bool) {
	limits, named := policy.Kinds[k.Name]
	parameters := slices.Clone(k.Parameters)
	for i := range parameters {
		p := &parameters[i]
		if limit, ok := limits.Max[p.Name]; ok {
			p.Maximum = min(p.Maximum, limit)
		}
		if p.Name != planName {
			if allowed, listed := limits.Values[p.Name]; listed { // those that remain, in the order of the kind
				p.Values = slices.DeleteFunc(slices.Clone(p.Values), func(v string) bool { return !slices.Contains(allowed, v) })
			}
			continue
		}
		p.Values = nil
		for _, offering := range o.Offerings {
			if _, _, ok := o.Choose(k, offering.Plan, policy); !ok || offering.Kind != k.Name {
				continue
			}
			p.Values = append(p.Values, offering.Plan)
			if offering.Declared {
				p.Minimum, p.Maximum = min(p.Minimum, len(offering.Plan)), max(p.Maximum, len(offering.Plan))
				p.Description += " " + offering.Plan + ": " + offering.Description + "."
			}
		}
		named = named && p.Values != nil
	}
	switch {
	case k.Connects(): // where its service is, whatever the policy says of placements
		named = named && slices.ContainsFunc(o.Offerings, func(d Offering) bool { return d.Kind == k.Name })
	case k.plans() == nil:
		_, _, named = o.Choose(k, "", policy)
	}
	return parameters, named
}

// OfferedPlan is what an agent gets with a plan. Region and Residency are what the placement promises of the
// data, which is nothing in a cluster.
type OfferedPlan struct {
	Plan        string `json:"plan"`
	Description string `json:"description"`
	Region      string `json:"region,omitempty"`
	Residency   string `json:"residency,omitempty"`
	// Interface is that of the connection which a Capacity of this plan would have.
	Interface string `json:"-"`
}

// Clouds are what a kind is where an agent with this policy can get it, each interface once.
func (o *Offers) Clouds(k *Kind, policy *Policy) (clouds []Cloud) {
	for _, offering := range o.Offerings {
		if offering.Kind != k.Name {
			continue
		}
		placement, open := o.open(offering, policy)
		if c := k.On(placement.Provider); open && !slices.ContainsFunc(clouds, func(other Cloud) bool { return other.Interface == c.Interface }) {
			clouds = append(clouds, c)
		}
	}
	return clouds
}

// OfferedPlans are those of a kind that an agent with this policy can have, where a request would be made now.
func (o *Offers) OfferedPlans(k *Kind, policy *Policy) (plans []OfferedPlan) {
	for _, offering := range o.Offerings {
		if offering.Kind != k.Name || offering.Plan == "" {
			continue
		}
		_, placement, ok := o.Choose(k, offering.Plan, policy)
		if !ok {
			continue
		}
		description := offering.Description
		if i := slices.IndexFunc(k.Plans, func(p Plan) bool { return p.Name == offering.Plan }); i >= 0 {
			description = k.Plans[i].size()
		}
		if more := k.On(placement.Provider).Plans; more != "" {
			description += " " + with(more, offering.Settings)
		}
		plans = append(plans, OfferedPlan{offering.Plan, description, placement.Region, placement.Residency, k.On(placement.Provider).Interface})
	}
	return plans
}
