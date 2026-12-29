// Package capacity is the model of a Capacity: its identity, its kinds and their
// parameters, the record of a request, and the phase that observed facts amount to. It
// performs no input or output. Specified in openspec, capability capacity-lifecycle.
package capacity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// OwnerAnnotation is on every resource made for a Capacity.
const OwnerAnnotation = "a2p.chussenot.github.io/owner"

var (
	namePattern  = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)
	agentPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,38}$`)
	// No character that GitLab, Markdown, a trailer or a path could act on.
	textPattern = regexp.MustCompile(`^[\p{L}\p{Nd}][\p{L}\p{Nd} ,.()'_-]*$`)
)

// ValidName says whether a Capacity can have this name.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// ValidAgent says whether an agent can have this name.
func ValidAgent(name string) bool { return agentPattern.MatchString(name) }

// Parameter describes one parameter of a kind. For an integer, Minimum and Maximum bound
// the value; for a string, the number of characters. Values and Immutable came with version
// 2026-12-25 of the capability, and are absent from what a kind says when it has none.
type Parameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Minimum  int    `json:"minimum"`
	Maximum  int    `json:"maximum"`
	// Values are the only ones a string can have, when it has listed values.
	Values []string `json:"values,omitempty"`
	// Immutable says that a change cannot change the parameter.
	Immutable   bool   `json:"immutable,omitempty"`
	Description string `json:"description"`

	// valid says what a string must do beyond its length, as "be the name of ...", or "" when it
	// does. It holds for a file of main too: a2p makes the names of resources from such a string.
	// A service must be of a kind that this version of the capability has; without a version, of any.
	valid func(value, version string) string
	// rising says that a change cannot lower the number.
	rising bool
}

// Parameters holds an int or a string per parameter.
type Parameters map[string]any

// UnmarshalJSON keeps whole numbers as int, so that parameters read back from a file or a
// record are equal to those that were requested.
func (p *Parameters) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if *p = nil; raw == nil {
		return nil
	}
	*p = Parameters{}
	for name, value := range raw {
		v, err := scalar(value)
		if err != nil {
			return fmt.Errorf("parameter %s: %w", name, err)
		}
		(*p)[name] = v
	}
	return nil
}

func scalar(raw json.RawMessage) (any, error) {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil || n <= -1e18 || n >= 1e18 { // the database takes 18 digits
		return nil, errors.New("neither a string nor a whole number")
	}
	return n, nil
}

// Problem is what is wrong with one field of a request. Path is a JSONPath.
type Problem struct{ Path, Content string }

// Kind is a kind of Capacity that can be requested.
type Kind struct {
	Name   string
	Prefix string // of the names of its resources: a2p-<Prefix>-<name>
	// Since is the version of the capability that introduced the kind. To an agent that
	// negotiated a former one, the kind does not exist (ADR-0016).
	Since       string
	Description string
	// Declared says that the code offers nothing of this kind, and has no module for it: a configuration says
	// where it can be made, and by what.
	Declared bool
	// ConnectsBy is the name of the kind that gives a workload the use of a Capacity of this kind, and empty when
	// nothing has to.
	ConnectsBy string
	// Once are the parameters that two living Capacities of this kind cannot both have in common, the one to
	// change last, and Taken says why. A kind that has them connects: it names a service and a namespace.
	Once  []string
	Taken string
	// Interface is what a Capacity of this kind speaks, and Attributes are the names of what a client must be
	// told: those of its connection, when it has one.
	Interface  string
	Attributes []string
	// Clouds has, by the provider of a placement, what is not the same there.
	Clouds     map[string]Cloud
	Parameters []Parameter
	// Loss says what a release destroys, for whoever merges it.
	Loss string
	// Remains says what a finished release leaves behind, if anything.
	Remains string
	// Plans are the rows behind the parameter plan of a kind that has one.
	Plans []Plan
	// SecretKeys are those of the Secret of an attachment to a Capacity of this kind.
	SecretKeys []string

	// attachmentName is the most characters of the name of such an attachment, when the kind has
	// a limit of its own.
	attachmentName int
}

// Cloud is what a kind is with one provider: how its Capacities are used there, what a finished release leaves behind,
// and what every plan has to say beside the description that a configuration gives it. A {setting} in these texts is
// that of the offering.
type Cloud struct {
	Interface  string
	Attributes []string
	Remains    string
	Plans      string
	// Refuses says what the provider does not take of a request that the kind accepts elsewhere.
	Refuses func(name string, p Parameters) []Problem
}

// On is what the kind is in the placements of a provider.
func (k *Kind) On(provider string) Cloud {
	if c, ok := k.Clouds[provider]; ok {
		return c
	}
	return Cloud{Interface: k.Interface, Attributes: k.Attributes, Remains: k.Remains}
}

// Left says what the release of a Capacity leaves behind, if anything, with the settings that were decided for it.
func (k *Kind) Left(provider string, s *Settings) string {
	if text := k.On(provider).Remains; s != nil {
		return with(text, s.Offering)
	}
	return k.On(provider).Remains
}

func with(text string, settings Parameters) string {
	for name, value := range settings {
		text = strings.ReplaceAll(text, "{"+name+"}", fmt.Sprint(value))
	}
	return text
}

// The table is filled when the package starts, not where it is declared: the file of an
// attachment is made with the table, for the kind of its service.
var kinds []*Kind

func init() {
	kinds = []*Kind{namespace, gitlabGroup, cache, redis, postgresql, mysql, rabbitmq, kafka, Attachment, objectStorage, access}
}

// Kinds returns every kind, in a fixed order.
func Kinds() []*Kind { return kinds }

// Add puts a kind in the table, and returns what takes it out again. It is for a test that
// needs a kind of its own, and that does not run beside other tests: a2p's kinds are in the
// table from the start.
func Add(k *Kind) (remove func()) {
	kinds = append(kinds, k)
	return func() { kinds = slices.DeleteFunc(kinds, func(other *Kind) bool { return other == k }) }
}

// In says whether the kind exists in this version of the capability. Versions are dates.
func (k *Kind) In(version string) bool { return k.Since <= version }

// Lookup returns the kind with this name, or nil.
func Lookup(name string) *Kind {
	for _, k := range kinds {
		if k.Name == name {
			return k
		}
	}
	return nil
}

// ID is the identity of a Capacity.
func ID(kind, name string) string { return kind + "." + name }

// ParseID returns nil when no Capacity can have this id.
func ParseID(id string) (*Kind, string) {
	kind, name, _ := strings.Cut(id, ".")
	k := Lookup(kind)
	if k == nil || !ValidName(name) {
		return nil, ""
	}
	return k, name
}

// ResourceName is the name of the resources of a Capacity.
func (k *Kind) ResourceName(name string) string { return "a2p-" + k.Prefix + "-" + name }

// Fits checks what was read back from GitLab. Not the ranges: the owner of main may go beyond what
// an agent can ask for. Nor whether the plan exists: it can be of a configuration, and who reads the
// settings of a file knows.
func (k *Kind) Fits(p Parameters) error {
	var plans []string
	if plan, _ := p[planName].(string); wordPattern.MatchString(plan) {
		plans = append(plans, plan)
	}
	raw := map[string]json.RawMessage{}
	for key, value := range p {
		raw[key], _ = json.Marshal(value)
	}
	if _, problems := k.check(raw, false, "", plans); len(problems) > 0 {
		return fmt.Errorf("%s: %s", problems[0].Path, problems[0].Content)
	}
	return nil
}

// Check validates the parameters of a request: all of them, and nothing else. A kind that this version of the
// capability does not have can be named as little as one that does not exist; without a version, every kind can.
// plans are those that the kind has beside those of the code.
func (k *Kind) Check(version string, raw map[string]json.RawMessage, plans ...string) (Parameters, []Problem) {
	return k.check(raw, true, version, plans)
}

// CheckName returns what is wrong with the name of a Capacity with these parameters, which
// Check accepted, when it is a valid name: the service that an attachment names can limit it.
func (k *Kind) CheckName(name string, p Parameters) []Problem {
	for _, r := range k.References(p) {
		if most := r.Kind.attachmentName; most > 0 && len(name) > most {
			return []Problem{{"$.name", fmt.Sprintf("the name of an attachment to a %s must have at most %d characters", r.Kind.Name, most)}}
		}
	}
	return nil
}

func (k *Kind) check(raw map[string]json.RawMessage, ranges bool, version string, plans []string) (Parameters, []Problem) {
	p := Parameters{}
	var problems []Problem
	fail := func(name, format string, args ...any) {
		problems = append(problems, Problem{"$.parameters." + name, fmt.Sprintf(format, args...)})
	}
	for _, d := range k.Parameters {
		value, ok := raw[d.Name]
		if !ok {
			fail(d.Name, "%s is required", d.Name)
			continue
		}
		v, err := scalar(value)
		switch v := v.(type) {
		case int:
			if d.Type != "integer" {
				fail(d.Name, "%s must be a string", d.Name)
			} else if ranges && (v < d.Minimum || v > d.Maximum) {
				fail(d.Name, "%s must be from %d to %d", d.Name, d.Minimum, d.Maximum)
			}
		case string:
			wrong := ""
			if d.valid != nil {
				wrong = d.valid(v, version)
			}
			switch n := utf8.RuneCountInString(v); {
			case err != nil || d.Type != "string":
				fail(d.Name, "%s must be a whole number", d.Name)
			case slices.Contains(d.Values, v):
			case d.Name == planName && slices.Contains(plans, v):
			case d.Name == planName && len(plans) > 0 && len(d.Values) > 0:
				// Not which ones the configuration added: this agent may have no right to them.
				fail(d.Name, "%s must be one of: %s, or another one that is listed for you", d.Name, strings.Join(d.Values, ", "))
			case d.Name == planName && len(d.Values) == 0:
				fail(d.Name, "%s must be one that is listed for you", d.Name)
			case len(d.Values) > 0:
				fail(d.Name, "%s must be one of: %s", d.Name, strings.Join(d.Values, ", "))
			case ranges && (n < d.Minimum || n > d.Maximum):
				fail(d.Name, "%s must have %d to %d characters", d.Name, d.Minimum, d.Maximum)
			case wrong != "":
				fail(d.Name, "%s must %s", d.Name, wrong)
			case !textPattern.MatchString(v):
				fail(d.Name, "%s must start with a letter or a digit and have only letters, digits, spaces and ,.()'_-", d.Name)
			}
		default:
			fail(d.Name, "%s must be %s", d.Name, map[string]string{"integer": "a whole number", "string": "a string"}[d.Type])
		}
		p[d.Name] = v
	}
	var unknown []string
	for name := range raw {
		if !slices.ContainsFunc(k.Parameters, func(d Parameter) bool { return d.Name == name }) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	for _, name := range unknown {
		problems = append(problems, Problem{JSONPath("$.parameters", name), "not a parameter of " + k.Name})
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return p, nil
}

var memberPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// JSONPath is the path of a member. It quotes a name that the short form cannot hold.
func JSONPath(parent, name string) string {
	if memberPattern.MatchString(name) {
		return parent + "." + name
	}
	return parent + "[" + strconv.Quote(name) + "]"
}

// OverLimit returns the parameters above the limits of a policy.
func (k *Kind) OverLimit(p Parameters, limits map[string]int) []Problem {
	var problems []Problem
	for _, d := range k.Parameters {
		limit, limited := limits[d.Name]
		if v, ok := p[d.Name].(int); ok && limited && v > limit {
			problems = append(problems, Problem{"$.parameters." + d.Name, fmt.Sprintf("%s is limited to %d for this agent", d.Name, limit)})
		}
	}
	return problems
}

// NotAllowed returns the parameters whose value the kind lists and a policy does not. A
// parameter without a list in the policy may have every value of the kind.
func (k *Kind) NotAllowed(p Parameters, values map[string][]string) []Problem {
	var problems []Problem
	for _, d := range k.Parameters {
		allowed, listed := values[d.Name]
		if v, ok := p[d.Name].(string); ok && listed && !slices.Contains(allowed, v) {
			limit := strings.Join(allowed, ", ")
			if limit == "" {
				limit = "nothing"
			}
			problems = append(problems, Problem{"$.parameters." + d.Name, fmt.Sprintf("%s is limited to %s for this agent", d.Name, limit)})
		}
	}
	return problems
}

// ChangesImmutable returns the immutable parameters that a change of main would change, and
// the numbers that only go up and that it would lower.
func (k *Kind) ChangesImmutable(main, asked Parameters) []Problem {
	var problems []Problem
	for _, d := range k.Parameters {
		was, _ := main[d.Name].(int)
		now, _ := asked[d.Name].(int)
		switch {
		case d.Immutable && main[d.Name] != asked[d.Name]:
			problems = append(problems, Problem{"$.parameters." + d.Name, d.Name + " cannot be changed: release the Capacity and request another"})
		case d.rising && now < was:
			problems = append(problems, Problem{"$.parameters." + d.Name, fmt.Sprintf("%s only goes up: it is %d, so it must be greater", d.Name, was)})
		}
	}
	return problems
}

// DecodeStrict refuses unknown fields and anything after the value.
func DecodeStrict(content []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(content))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one JSON value")
	}
	return nil
}

var namespace = &Kind{
	Name:        "namespace",
	Prefix:      "ns",
	Since:       "2026-12-24",
	Description: "A Kubernetes namespace with a limit on what its pods may use, and default requests for containers that state none.",
	Parameters: []Parameter{
		{Name: "cpu_millicores", Type: "integer", Required: true, Minimum: 100, Maximum: 4000, Description: "Most CPU that the pods may request together, in thousandths of a core."},
		{Name: "memory_mib", Type: "integer", Required: true, Minimum: 128, Maximum: 8192, Description: "Most memory that the pods may request, and be limited to, together, in MiB."},
		{Name: "pods", Type: "integer", Required: true, Minimum: 1, Maximum: 50, Description: "Most pods."},
	},
	Loss: "the namespace and everything in it",
}

var gitlabGroup = &Kind{
	Name:        "gitlab-group",
	Prefix:      "group",
	Since:       "2026-12-24",
	Description: "A private group in the platform's GitLab.",
	Parameters: []Parameter{
		{Name: "description", Type: "string", Required: true, Minimum: 1, Maximum: 200, Description: "What the group is for. Letters, digits, spaces and ,.()'_- only."},
	},
	Loss:    "the group and its projects, once GitLab's own delay has passed",
	Remains: "GitLab keeps the group, renamed, until the date of its own removal, which a2p does not see.",
}

var cache = &Kind{
	Name:   "cache",
	Prefix: "cache",
	Since:  "2026-12-24",
	Description: "An in-memory Redis at cache.a2p-cache-NAME.svc:6379, inside the cluster. " +
		"It has no password and no network restriction, so every pod of the cluster can read and write it: not for secrets.",
	Parameters: []Parameter{
		{Name: "memory_mib", Type: "integer", Required: true, Minimum: 16, Maximum: 256, Description: "The most it keeps, in MiB, before it evicts the least recently used keys."},
	},
	Loss: "the cache and everything it holds",
}

// service makes the kind of a service (ADR-0014): a kind of 2026-12-25 with plans. The literal has
// what a service has of its own: its name, its prefix, its texts, and what an attachment to it gets.
func service(k Kind, plans []Plan) *Kind {
	k.Since, k.Plans, k.Attributes = "2026-12-25", plans, []string{"host", "port"}
	k.Parameters = []Parameter{planParameter(plans)}
	return &k
}

var redis = service(Kind{
	Name:   "redis",
	Prefix: "redis",
	Description: "A Redis that keeps its data on a volume, at redis.a2p-redis-NAME.svc:6379, inside the cluster. " +
		"It serves only the users of its attachments, each with a password: request an attachment to use it. " +
		"Every pod of the cluster can reach its port and a2p does not encrypt the connection, so the password is the only protection. " +
		"It is one pod with one volume and no backup, and refuses writes when the memory of its plan is full. " +
		"A pod that does not start shows as reconciling until it starts or the redis is released.",
	ConnectsBy: "attachment",
	Interface:  "redis",
	SecretKeys: []string{"host", "port", "username", "password", "url", "rotation"},
	Loss:       "the redis, its keys, its volume and its users: nothing of them can be restored",
}, redisPlans)
