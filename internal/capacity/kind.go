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
	valid func(value string) string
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
	Provisioner string
	// Executes applies main, and Provides says what became of the resources: the sources of the
	// conditions Applied and Available.
	Executes, Provides string
	Description        string
	// Attachable says that an attachment can name a Capacity of this kind as its service.
	Attachable bool
	Parameters []Parameter
	// Loss says what a release destroys, for whoever merges it.
	Loss string
	// Remains says what a finished release leaves behind, if anything.
	Remains string

	directory string
	render    func(name, owner string, p Parameters) any
	parse     func(content []byte) (owner string, p Parameters, err error)
	// connection is that of a kind which has one.
	connection func(name string, p Parameters) any
	// secretKeys are those of the Secret of an attachment to a Capacity of this kind.
	secretKeys []string
	// attachmentName is the most characters of the name of such an attachment, when the kind has
	// a limit of its own.
	attachmentName int
}

// The table is filled when the package starts, not where it is declared: the file of an
// attachment is made with the table, for the kind of its service.
var kinds []*Kind

func init() {
	kinds = []*Kind{namespace, gitlabGroup, cache, redis, postgresql, mysql, rabbitmq, kafka, Attachment}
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

// Directory holds the files of this kind, relative to the repository.
func (k *Kind) Directory() string { return k.directory }

// Path is the file of a Capacity.
func (k *Kind) Path(name string) string { return k.directory + "/" + name + ".json" }

// Address is the connection of a service: where it listens inside the cluster.
type Address struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Connection is where a Capacity is used from once it is ready, or nil for a kind without
// one. It holds references only, never a credential, and is made from the kind, the name and
// the parameters: nothing is read for it.
func (k *Kind) Connection(name string, p Parameters) any {
	if k.connection == nil {
		return nil
	}
	return k.connection(name, p)
}

// Render returns the content of the file of a Capacity.
func (k *Kind) Render(name, owner string, p Parameters) ([]byte, error) {
	content, err := json.MarshalIndent(k.render(name, owner, p), "", "  ")
	return append(content, '\n'), err
}

// Parse reads the file of a Capacity back. It fails on a file that Render would not have
// written for the owner and the parameters it found.
func (k *Kind) Parse(name string, content []byte) (owner string, p Parameters, err error) {
	owner, p, err = k.parse(content)
	if err != nil {
		return "", nil, err
	}
	if !ValidAgent(owner) {
		return "", nil, errors.New("no valid owner")
	}
	if err := k.fits(p); err != nil {
		return "", nil, err
	}
	want, err := k.Render(name, owner, p)
	if err != nil {
		return "", nil, err
	}
	if !sameJSON(want, content) {
		return "", nil, errors.New("not a file a2p writes")
	}
	return owner, p, nil
}

// fits checks what was read back from GitLab. Not the ranges: the owner of main may go beyond what
// an agent can ask for.
func (k *Kind) fits(p Parameters) error {
	raw := map[string]json.RawMessage{}
	for key, value := range p {
		raw[key], _ = json.Marshal(value)
	}
	if _, problems := k.check(raw, false); len(problems) > 0 {
		return fmt.Errorf("%s: %s", problems[0].Path, problems[0].Content)
	}
	return nil
}

func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	// Marshal sorts the keys.
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return bytes.Equal(p, q)
}

// Check validates the parameters of a request: all of them, and nothing else.
func (k *Kind) Check(raw map[string]json.RawMessage) (Parameters, []Problem) {
	return k.check(raw, true)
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

func (k *Kind) check(raw map[string]json.RawMessage, ranges bool) (Parameters, []Problem) {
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
				wrong = d.valid(v)
			}
			switch n := utf8.RuneCountInString(v); {
			case err != nil || d.Type != "string":
				fail(d.Name, "%s must be a whole number", d.Name)
			case len(d.Values) > 0 && !slices.Contains(d.Values, v):
				// Also for a file of main: a2p knows nothing of a value that is not listed.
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
			problems = append(problems, Problem{"$.parameters." + d.Name, fmt.Sprintf("%s is limited to %s for this agent", d.Name, strings.Join(allowed, ", "))})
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

// decodeStrict refuses unknown fields and anything after the value.
func decodeStrict(content []byte, into any) error {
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

type namespaceFile struct {
	Owner      string     `json:"owner"`
	Parameters Parameters `json:"parameters"`
}

var namespace = &Kind{
	Name:        "namespace",
	Prefix:      "ns",
	Since:       "2026-12-24",
	Provisioner: "terraform",
	Executes:    "gitlab",
	Provides:    "kubernetes",
	Description: "A Kubernetes namespace with a limit on what its pods may use, and default requests for containers that state none.",
	Parameters: []Parameter{
		{Name: "cpu_millicores", Type: "integer", Required: true, Minimum: 100, Maximum: 4000, Description: "Most CPU that the pods may request together, in thousandths of a core."},
		{Name: "memory_mib", Type: "integer", Required: true, Minimum: 128, Maximum: 8192, Description: "Most memory that the pods may request, and be limited to, together, in MiB."},
		{Name: "pods", Type: "integer", Required: true, Minimum: 1, Maximum: 50, Description: "Most pods."},
	},
	Loss:      "the namespace and everything in it",
	directory: "terraform/platform/capacity",
	render: func(_, owner string, p Parameters) any {
		return namespaceFile{owner, p}
	},
	parse: func(content []byte) (string, Parameters, error) {
		var f namespaceFile
		err := decodeStrict(content, &f)
		return f.Owner, f.Parameters, err
	},
}

// GroupNamespace is the namespace of the objects of the kind gitlab-group.
const GroupNamespace = "a2p-groups"

// Group is Crossplane's object for a GitLab group, with only what a2p writes in it.
type Group struct {
	APIVersion string   `json:"apiVersion"`
	Kind       string   `json:"kind"`
	Metadata   Metadata `json:"metadata"`
	Spec       struct {
		ProviderConfigRef struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"providerConfigRef"`
		ForProvider struct {
			Name        string `json:"name"`
			Path        string `json:"path"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			// GitLab only schedules a removal: Crossplane does not wait days for it.
			RemoveFinalizerOnPendingDeletion bool `json:"removeFinalizerOnPendingDeletion"`
		} `json:"forProvider"`
	} `json:"spec"`
}

// Metadata is that of an object a2p writes.
type Metadata struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Annotations map[string]string `json:"annotations"`
	Finalizers  []string          `json:"finalizers,omitempty"`
}

var gitlabGroup = &Kind{
	Name:        "gitlab-group",
	Prefix:      "group",
	Since:       "2026-12-24",
	Provisioner: "crossplane",
	Executes:    "argocd",
	Provides:    "crossplane",
	Description: "A private group in the platform's GitLab.",
	Parameters: []Parameter{
		{Name: "description", Type: "string", Required: true, Minimum: 1, Maximum: 200, Description: "What the group is for. Letters, digits, spaces and ,.()'_- only."},
	},
	Loss:      "the group and its projects, once GitLab's own delay has passed",
	Remains:   "GitLab keeps the group, renamed, until the date of its own removal, which a2p does not see.",
	directory: "platform/a2p-groups",
	render: func(name, owner string, p Parameters) any {
		g := Group{APIVersion: "groups.gitlab.m.crossplane.io/v1alpha1", Kind: "Group"}
		g.Metadata = Metadata{Name: "a2p-group-" + name, Namespace: GroupNamespace, Annotations: map[string]string{OwnerAnnotation: owner}}
		g.Spec.ProviderConfigRef.Kind, g.Spec.ProviderConfigRef.Name = "ClusterProviderConfig", "default"
		f := &g.Spec.ForProvider
		f.Name, f.Path, f.Visibility, f.RemoveFinalizerOnPendingDeletion = g.Metadata.Name, g.Metadata.Name, "private", true
		f.Description, _ = p["description"].(string)
		return g
	},
	parse: func(content []byte) (string, Parameters, error) {
		var g Group
		err := decodeStrict(content, &g)
		return g.Metadata.Annotations[OwnerAnnotation], Parameters{"description": g.Spec.ForProvider.Description}, err
	},
}

// Application is Argo CD's object for a Capacity that it installs from a chart of the repository.
type Application struct {
	APIVersion string   `json:"apiVersion"`
	Kind       string   `json:"kind"`
	Metadata   Metadata `json:"metadata"`
	Spec       struct {
		Project     string            `json:"project"`
		Source      ApplicationSource `json:"source"`
		Destination struct {
			Server string `json:"server"`
		} `json:"destination"`
		SyncPolicy struct {
			Automated struct {
				Prune    bool `json:"prune"`
				SelfHeal bool `json:"selfHeal"`
			} `json:"automated"`
			// Retry is that of a kind whose file limits the attempts of a synchronization.
			Retry *SyncRetry `json:"retry,omitempty"`
		} `json:"syncPolicy"`
	} `json:"spec"`
}

// SyncRetry is how often Argo CD makes a failed synchronization again, and how long it waits.
type SyncRetry struct {
	Limit   int `json:"limit"`
	Backoff struct {
		Duration    string `json:"duration"`
		Factor      int    `json:"factor"`
		MaxDuration string `json:"maxDuration"`
	} `json:"backoff"`
}

// ApplicationSource is what an Application installs: a chart of the repository, with the
// values a2p gives it, which are those of the kind.
type ApplicationSource struct {
	RepoURL        string `json:"repoURL"`
	TargetRevision string `json:"targetRevision"`
	Path           string `json:"path"`
	Helm           struct {
		ValuesObject json.RawMessage `json:"valuesObject"`
	} `json:"helm"`
}

// chartValues are those a2p gives the chart of a cache or of a service. A kind with plans gives the name of the plan and
// its settings, those that its plans have; a cache has neither a plan nor storage.
type chartValues struct {
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Plan           string `json:"plan,omitempty"`
	MemoryMiB      int    `json:"memoryMiB"`
	StorageMiB     int    `json:"storageMiB,omitempty"`
	MaxConnections int    `json:"maxConnections,omitempty"`
}

func chartSource(chart string, values any) ApplicationSource {
	s := ApplicationSource{RepoURL: "http://gitlab.gitlab.svc/root/a2p.git", TargetRevision: "main", Path: "platform/" + chart}
	s.Helm.ValuesObject, _ = json.Marshal(values) // strings and whole numbers: it cannot fail
	return s
}

// CacheSource is what the Application of a cache must install.
func CacheSource(name, owner string, p Parameters) ApplicationSource {
	memory, _ := p["memory_mib"].(int)
	return chartSource("cache", chartValues{Name: name, Owner: owner, MemoryMiB: memory})
}

// planSource is what the Application of a Capacity with a plan must install: the chart, with
// the name of the plan and its settings from the table, so that the chart needs no table.
func planSource(chart string, plans []Plan, name, owner string, p Parameters) ApplicationSource {
	v := chartValues{Name: name, Owner: owner}
	v.Plan, _ = p["plan"].(string)
	if i := slices.IndexFunc(plans, func(plan Plan) bool { return plan.Name == v.Plan }); i >= 0 {
		v.MemoryMiB, v.StorageMiB, v.MaxConnections = plans[i].MemoryMiB, plans[i].StorageMiB, plans[i].MaxConnections
	}
	return chartSource(chart, v)
}

// application is the file of a Capacity that Argo CD installs from a chart: an Application
// with the name of the Capacity's resources, kept in step with main.
func application(name, owner string, source ApplicationSource) Application {
	a := Application{APIVersion: "argoproj.io/v1alpha1", Kind: "Application"}
	a.Metadata = Metadata{
		Name: name, Namespace: "argocd", Annotations: map[string]string{OwnerAnnotation: owner},
		// Argo CD removes what the Application installed before the Application itself.
		Finalizers: []string{"resources-finalizer.argocd.argoproj.io"},
	}
	a.Spec.Project, a.Spec.Source = "default", source
	a.Spec.Destination.Server = "https://kubernetes.default.svc"
	a.Spec.SyncPolicy.Automated.Prune, a.Spec.SyncPolicy.Automated.SelfHeal = true, true
	return a
}

// parseApplication reads the owner and the values of such a file. Parse then compares the
// whole file with the one a2p writes for them.
func parseApplication(content []byte, values any) (owner string, err error) {
	var a Application
	if err = decodeStrict(content, &a); err == nil {
		err = decodeStrict(a.Spec.Source.Helm.ValuesObject, values)
	}
	return a.Metadata.Annotations[OwnerAnnotation], err
}

var cache = &Kind{
	Name:        "cache",
	Prefix:      "cache",
	Since:       "2026-12-24",
	Provisioner: "argocd",
	Executes:    "argocd",
	Provides:    "argocd",
	Description: "An in-memory Redis at cache.a2p-cache-NAME.svc:6379, inside the cluster. " +
		"It has no password and no network restriction, so every pod of the cluster can read and write it: not for secrets.",
	Parameters: []Parameter{
		{Name: "memory_mib", Type: "integer", Required: true, Minimum: 16, Maximum: 256, Description: "The most it keeps, in MiB, before it evicts the least recently used keys."},
	},
	Loss:      "the cache and everything it holds",
	directory: "platform/a2p-caches",
	render: func(name, owner string, p Parameters) any {
		return application("a2p-cache-"+name, owner, CacheSource(name, owner, p))
	},
	parse: func(content []byte) (string, Parameters, error) {
		var v chartValues
		owner, err := parseApplication(content, &v)
		return owner, Parameters{"memory_mib": v.MemoryMiB}, err
	},
}

// service makes the kind of a service (ADR-0014): a kind of 2026-12-25 with plans, whose
// Capacity is an Application of the chart platform/<kind>, written in platform/a2p-<kind>, and
// which listens at <kind>.a2p-<prefix>-<name>.svc on this port. Its file states the settings of
// the plan, and reading it compares them with the table. The literal has what a service has of
// its own: its name, its prefix, its texts, and what an attachment to it gets.
func service(k Kind, port int, plans []Plan) *Kind {
	k.Since, k.Provisioner, k.Executes, k.Provides = "2026-12-25", "argocd", "argocd", "argocd"
	k.Parameters = []Parameter{planParameter(plans)}
	k.directory = "platform/a2p-" + k.Name
	k.render = func(name, owner string, p Parameters) any {
		return application(k.ResourceName(name), owner, planSource(k.Name, plans, name, owner, p))
	}
	k.parse = func(content []byte) (string, Parameters, error) {
		var v chartValues
		owner, err := parseApplication(content, &v)
		return owner, Parameters{"plan": v.Plan}, err
	}
	k.connection = func(name string, _ Parameters) any {
		return Address{Host: k.Name + "." + k.ResourceName(name) + ".svc", Port: port}
	}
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
	Attachable: true,
	secretKeys: []string{"host", "port", "username", "password", "url", "rotation"},
	Loss:       "the redis, its keys, its volume and its users: nothing of them can be restored",
}, 6379, redisPlans)
