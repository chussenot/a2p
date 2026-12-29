package capacity

import (
	"encoding/json/jsontext"
	"fmt"
	"regexp"
	"time"
)

// Local is the placement that always exists: the cluster of a2p.
const Local = "local"

// providers of a placement, with the form of an account: a cloud has one, and a region.
var providers = map[string]*regexp.Regexp{
	"kubernetes": nil,
	"aws":        regexp.MustCompile(`^[0-9]{12}$`),
	"gcp":        regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`),
}

// wordPattern is the form of what an operator names: a placement, a plan, an environment.
var wordPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$`)

// ValidWord says whether an operator can name something so.
func ValidWord(name string) bool { return wordPattern.MatchString(name) }

// Placement is a place where Capacities can be made, under a name that means one place for ever
// (ADR-0019). It holds no credential and names no role: those are the run plane's.
type Placement struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Cluster is the name of the one where its engine and its workloads are, empty for that of a2p.
	Cluster     string `json:"cluster,omitempty"`
	Account     string `json:"account,omitempty"`
	Region      string `json:"region,omitempty"`
	Residency   string `json:"residency,omitempty"`
	Environment string `json:"environment"` // a word for people and labels
	// EvidenceMaxAge is how old the word of an engine may be about what a2p cannot read itself, as "26h".
	EvidenceMaxAge string `json:"evidence_max_age,omitempty"`
	// Modules has, by the name of a module, what this one needs to know of the place. Nobody else reads it.
	Modules map[string]jsontext.Value `json:",embed"`
}

// Place is what the name of a placement stands for, for ever.
type Place struct {
	Provider string `json:"provider"`
	Cluster  string `json:"cluster"`
	Account  string `json:"account"`
	Region   string `json:"region"`
}

// Place is where it is.
func (p Placement) Place() Place { return Place{p.Provider, p.Cluster, p.Account, p.Region} }

// The bounds of a maximum age, and the one of a placement that does not say it: enough for a look a day.
const leastMaxAge, mostMaxAge, defaultMaxAge = 10 * time.Minute, 7 * 24 * time.Hour, 26 * time.Hour

// MaxAge is how old evidence may be before nothing can be said from it.
func (p Placement) MaxAge() time.Duration {
	if age, err := time.ParseDuration(p.EvidenceMaxAge); err == nil {
		return age
	}
	return defaultMaxAge
}

// check returns what is wrong with a declared placement.
func (p Placement) check() (faults []error) {
	fail := func(format string, args ...any) {
		faults = append(faults, fmt.Errorf("placement %q: "+format, append([]any{p.Name}, args...)...))
	}
	word := func(name, value string) {
		if !wordPattern.MatchString(value) {
			fail("%s must have 1 to 32 lower-case letters, digits and hyphens, start with a letter and not end with a hyphen", name)
		}
	}
	word("name", p.Name)
	word("environment", p.Environment)
	if p.EvidenceMaxAge != "" {
		if age, err := time.ParseDuration(p.EvidenceMaxAge); err != nil || age < leastMaxAge || age > mostMaxAge {
			fail("evidence_max_age must be a time from 10m to 168h, as 26h")
		}
	}
	account, known := providers[p.Provider]
	switch {
	case !known:
		fail("provider must be kubernetes, aws or gcp")
	case p.Name == Local && account != nil:
		fail("its provider is kubernetes")
	case p.Name == Local && p.Cluster != "":
		fail("it is the cluster of a2p, and names no other")
	case account != nil:
		word("region", p.Region)
		word("residency", p.Residency)
		if !account.MatchString(p.Account) {
			fail("account is not one of %s", p.Provider)
		}
	case p.Account+p.Region+p.Residency != "":
		fail("only a cloud has an account, a region and a residency")
	}
	return faults
}
