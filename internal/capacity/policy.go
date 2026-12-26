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
	MaxOpenChanges int               `json:"max_open_changes"`
	Kinds          map[string]Limits `json:"kinds"`
}

// Limits are those of a kind. A parameter that is not named has the range of the kind, and
// every value that the kind lists.
type Limits struct {
	Max map[string]int `json:"max,omitempty"`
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
// cannot be: none, one that the kind does not list, or some for a parameter without listed values.
func (p *Policy) Check() error {
	if p.MaxOpenChanges < 1 {
		return errors.New("max_open_changes must be at least 1")
	}
	if len(p.Kinds) == 0 {
		return errors.New("kinds is missing")
	}
	for name, limits := range p.Kinds {
		k := Lookup(name)
		if k == nil {
			return fmt.Errorf("there is no kind %q", name)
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
			i := slices.IndexFunc(k.Parameters, func(p Parameter) bool { return p.Name == parameter && len(p.Values) > 0 })
			if i < 0 {
				return fmt.Errorf("%s has no listed values for %q", name, parameter)
			}
			if len(values) == 0 {
				return fmt.Errorf("%s: the values of %s are an empty list, which allows nothing", name, parameter)
			}
			for _, value := range values {
				if !slices.Contains(k.Parameters[i].Values, value) {
					return fmt.Errorf("%s: %s has no value %q", name, parameter, value)
				}
			}
		}
	}
	return nil
}
