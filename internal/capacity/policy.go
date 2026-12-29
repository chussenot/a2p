package capacity

import (
	"encoding/json/v2" // v1 takes "Max" for "max"
	"errors"
	"fmt"
	"slices"
)

// DefaultOpenChanges is the number of open changes of a policy that states none.
const DefaultOpenChanges = 5

// Policy is what an agent may request.
type Policy struct {
	MaxOpenChanges int `json:"max_open_changes"`
	// Placements are those where the agent can get something new: without a list, Local only.
	Placements []string          `json:"placements,omitempty"`
	Kinds      map[string]Limits `json:"kinds"`
}

// Opened are the names of the placements that the policy opens. One that the configuration does not
// have opens nothing.
func (p *Policy) Opened() []string {
	if p.Placements == nil {
		return []string{Local}
	}
	return p.Placements
}

// Limits are those of a kind. A parameter that is not named has the range of the kind, and
// every value that the code lists: a plan that an operator added must be named.
type Limits struct {
	// MaxCapacities is how many the agent can have at a time. Without it there is no limit.
	MaxCapacities *int           `json:"max_capacities,omitempty"`
	Max           map[string]int `json:"max,omitempty"`
	// Values are those the agent may use, for a parameter with listed values.
	Values map[string][]string `json:"values,omitempty"`
}

// ParsePolicy reads a policy and refuses anything it does not understand: a typing error in a
// limit must not lift it.
func ParsePolicy(content []byte) (*Policy, error) {
	p := Policy{MaxOpenChanges: DefaultOpenChanges}
	if err := json.Unmarshal(content, &p, json.RejectUnknownMembers(true)); err != nil {
		return nil, err
	}
	return &p, p.Check()
}

// Check refuses a policy that names an unknown kind or parameter, or that lists values which
// cannot be: none, one that the kind does not list, or some for a parameter without listed values. The
// plans and placements that a server has are in its configuration: of those only the form is checked.
func (p *Policy) Check() error {
	if p.MaxOpenChanges < 1 {
		return errors.New("max_open_changes must be at least 1")
	}
	if p.Placements != nil && len(p.Placements) == 0 {
		return errors.New("placements is an empty list, which allows nothing")
	}
	for i, name := range p.Placements {
		if !wordPattern.MatchString(name) || slices.Contains(p.Placements[:i], name) {
			return fmt.Errorf("placements: %q cannot be the name of one, or is there twice", name)
		}
	}
	if len(p.Kinds) == 0 {
		return errors.New("kinds is missing")
	}
	for name, limits := range p.Kinds {
		k := Lookup(name)
		if k == nil {
			return fmt.Errorf("there is no kind %q", name)
		}
		if n := limits.MaxCapacities; n != nil && *n < 1 {
			return fmt.Errorf("%s: max_capacities must be at least 1. An agent cannot request a kind that its policy does not name", name)
		}
		for parameter, limit := range limits.Max {
			i := slices.IndexFunc(k.Parameters, func(p Parameter) bool { return p.Name == parameter && p.Type == "integer" })
			if i < 0 {
				return fmt.Errorf("%s has no number %q", name, parameter)
			}
			if limit < k.Parameters[i].Minimum {
				return fmt.Errorf("%s: the limit of %s is below its minimum, %d", name, parameter, k.Parameters[i].Minimum)
			}
		}
		for parameter, values := range limits.Values {
			i := slices.IndexFunc(k.Parameters, func(p Parameter) bool { return p.Name == parameter && (len(p.Values) > 0 || p.Name == planName) })
			if i < 0 {
				return fmt.Errorf("%s has no listed values for %q", name, parameter)
			}
			if len(values) == 0 {
				return fmt.Errorf("%s: the values of %s are an empty list, which allows nothing", name, parameter)
			}
			for _, value := range values {
				if !slices.Contains(k.Parameters[i].Values, value) && (parameter != planName || !wordPattern.MatchString(value)) {
					return fmt.Errorf("%s: %s has no value %q", name, parameter, value)
				}
			}
		}
	}
	return nil
}

// Foreign are the plans that a policy names and the code does not have, each as redis.tiny. They can be
// those of a configuration, or typing errors.
func (p *Policy) Foreign() (plans []string) {
	for _, k := range kinds {
		for _, plan := range p.Kinds[k.Name].Values[planName] {
			if !slices.Contains(k.plans(), plan) {
				plans = append(plans, k.Name+"."+plan)
			}
		}
	}
	return plans
}
