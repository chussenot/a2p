package capacity

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// moduleOf stands for the registry of modules.
func moduleOf(kind string) string {
	if kind == "namespace" {
		return "terraform"
	}
	return "argocd"
}

// The placements and offerings of the design, with one of a cloud.
const declared = `{
  "placements": [
    {"name": "local-b", "provider": "kubernetes", "environment": "development", "argocd": {"project": "a2p-local-b"}},
    {"name": "aws-eu", "provider": "aws", "account": "123456789012", "region": "eu-west-1", "residency": "eu", "environment": "production"}
  ],
  "offerings": [
    {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b", "local"], "description": "64 MiB, 256 MiB of storage", "settings": {"memory_mib": 64, "storage_mib": 256}},
    {"kind": "attachment", "module": "argocd", "placements": ["local-b"], "description": "For services of local-b"}
  ]
}`

func offers(t *testing.T, configuration string) (*Offers, error) {
	t.Helper()
	var c struct {
		Placements []Placement `json:"placements"`
		Offerings  []Offering  `json:"offerings"`
	}
	if err := json.Unmarshal([]byte(configuration), &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	return NewOffers(moduleOf, c.Placements, c.Offerings)
}

func policy(t *testing.T, content string) *Policy {
	t.Helper()
	p, err := ParsePolicy([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Without a configuration there is what the code has, in local.
func TestOffersOfTheCode(t *testing.T) {
	o, err := offers(t, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, offering := range o.Offerings {
		if offering.Declared || !reflect.DeepEqual(offering.Placements, []string{Local}) || offering.Module != moduleOf(offering.Kind) {
			t.Errorf("%+v", offering)
		}
		got = append(got, offering.Kind+"/"+offering.Plan)
	}
	want := "namespace/ gitlab-group/ cache/ redis/small redis/medium postgresql/small postgresql/medium mysql/small mysql/medium " +
		"rabbitmq/small rabbitmq/medium kafka/small kafka/medium attachment/"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
	// What an agent reads of a kind is what the kind says.
	all := policy(t, `{"kinds": {"redis": {}, "namespace": {}, "attachment": {}}}`)
	for _, k := range Kinds() {
		parameters, ok := o.Parameters(k, all)
		if _, named := all.Kinds[k.Name]; ok != named || ok && fmt.Sprintf("%+v", parameters) != fmt.Sprintf("%+v", k.Parameters) {
			t.Errorf("%s: %v, %+v", k.Name, ok, parameters)
		}
	}
}

// Each row of the table of the design: who may use what.
func TestChoose(t *testing.T) {
	o, err := offers(t, declared)
	if err != nil {
		t.Fatal(err)
	}
	// A declared offering of a kind without plans takes the place of that of the code.
	replaced, err := offers(t, `{"placements": [{"name": "local-b", "provider": "kubernetes", "environment": "development"}],
		"offerings": [{"kind": "namespace", "module": "terraform", "placements": ["local-b"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		offers             *Offers
		kind, plan, policy string
		want               string // no placement when it is refused
	}{
		"the code's plan, no lists":                     {o, "redis", "small", `{"kinds": {"redis": {}}}`, Local},
		"the code's plan, listed":                       {o, "redis", "small", `{"kinds": {"redis": {"values": {"plan": ["small"]}}}}`, Local},
		"the code's plan, another one listed":           {o, "redis", "small", `{"kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`, ""},
		"the code's plan, without local":                {o, "redis", "small", `{"placements": ["local-b"], "kinds": {"redis": {}}}`, ""},
		"the code's plan, kind not named":               {o, "redis", "small", `{"kinds": {"kafka": {}}}`, ""},
		"a declared plan, listed, no placements":        {o, "redis", "tiny", `{"kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`, Local},
		"a declared plan, listed, first placement":      {o, "redis", "tiny", `{"placements": ["local", "local-b"], "kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`, "local-b"},
		"a declared plan, listed, second placement":     {o, "redis", "tiny", `{"placements": ["local"], "kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`, Local},
		"a declared plan, listed, no allowed placement": {o, "redis", "tiny", `{"placements": ["locla"], "kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`, ""},
		"a declared plan, not listed, in local too":     {o, "redis", "tiny", `{"placements": ["local", "local-b"], "kinds": {"redis": {}}}`, ""},
		"a declared plan, kind not named":               {o, "redis", "tiny", `{"placements": ["local-b"], "kinds": {"kafka": {}}}`, ""},
		"a plan that nothing offers":                    {o, "redis", "huge", `{"kinds": {"redis": {"values": {"plan": ["huge"]}}}}`, ""},
		"without plans, the code's":                     {o, "cache", "", `{"kinds": {"cache": {}}}`, Local},
		"without plans, the code's, without local":      {o, "cache", "", `{"placements": ["local-b"], "kinds": {"cache": {}}}`, ""},
		"without plans, declared, placement listed":     {replaced, "namespace", "", `{"placements": ["local-b"], "kinds": {"namespace": {}}}`, "local-b"},
		"without plans, declared, placement not listed": {replaced, "namespace", "", `{"kinds": {"namespace": {}}}`, ""},
	} {
		offering, placement, ok := c.offers.Choose(Lookup(c.kind), c.plan, policy(t, c.policy))
		if ok != (c.want != "") || placement.Name != c.want || ok && (offering.Kind != c.kind || offering.Plan != c.plan) {
			t.Errorf("%s: %+v in %q, %v", name, offering, placement.Name, ok)
		}
	}
}

// An agent reads of a plan what it is and where its data would be: of the place that a request would get, and not
// of the others. Nothing says the name or the account of any.
func TestOfferedPlans(t *testing.T) {
	o, err := offers(t, `{"placements": [
			{"name": "paris", "provider": "aws", "account": "111122223333", "region": "eu-west-3", "residency": "eu", "environment": "production"},
			{"name": "belgium", "provider": "gcp", "account": "music-data", "region": "europe-west1", "residency": "be", "environment": "production"}],
		"offerings": [
			{"kind": "redis", "plan": "far", "module": "terraform", "placements": ["paris", "belgium"], "description": "Two copies"},
			{"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local"], "description": "64 MiB"},
			{"kind": "attachment", "module": "terraform", "placements": ["paris", "belgium"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	const ofTheCode = `{"plan":"small","description":"64 MiB of memory and 512 MiB of storage"},{"plan":"medium","description":"256 MiB of memory and 2048 MiB of storage"}`
	for who, c := range map[string]struct{ policy, want string }{
		"no lists":           {`{"kinds": {"redis": {}}}`, `[` + ofTheCode + `]`},
		"no placement":       {`{"kinds": {"redis": {"values": {"plan": ["small", "medium", "tiny", "far"]}}}}`, `[` + ofTheCode + `,{"plan":"tiny","description":"64 MiB"}]`},
		"the first of two":   {`{"placements": ["paris", "belgium"], "kinds": {"redis": {"values": {"plan": ["far"]}}}}`, `[{"plan":"far","description":"Two copies","region":"eu-west-3","residency":"eu"}]`},
		"the second of two":  {`{"placements": ["belgium"], "kinds": {"redis": {"values": {"plan": ["far"]}}}}`, `[{"plan":"far","description":"Two copies","region":"europe-west1","residency":"be"}]`},
		"a plan that is not": {`{"placements": ["paris"], "kinds": {"redis": {"values": {"plan": ["huge"]}}}}`, `[]`},
	} {
		got, err := json.Marshal(o.OfferedPlans(Lookup("redis"), policy(t, c.policy)))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: got  %s, %v\nwant %s", who, got, err, c.want)
		}
	}
}

// An attachment goes where its service is, whatever placements a policy lists.
func TestOfferingOfAnAttachment(t *testing.T) {
	o, err := offers(t, declared)
	if err != nil {
		t.Fatal(err)
	}
	for placement, isDeclared := range map[string]bool{Local: false, "local-b": true} {
		if offering, ok := o.At(Attachment, "argocd", placement); !ok || offering.Declared != isDeclared {
			t.Errorf("%s: %+v, %v", placement, offering, ok)
		}
	}
	if _, ok := o.At(Attachment, "argocd", "aws-eu"); ok {
		t.Error("an attachment is offered where nobody offers one")
	}
	if _, ok := o.At(Attachment, "terraform", Local); !ok {
		t.Error("an attachment is not offered for a service that another module made")
	}
	if _, ok := o.Parameters(Attachment, policy(t, `{"placements": ["aws-eu"], "kinds": {"attachment": {}}}`)); !ok {
		t.Error("the kind is opened by its name, and the agent does not see it")
	}
}

// A kind of which the code offers nothing: an agent sees it where a configuration offers it, and an access follows
// its service to the module that made it.
func TestOffersOfAConfigurationAlone(t *testing.T) {
	const everything = `{"placements": ["local", "aws-eu"], "kinds": {"object-storage": {"values": {"plan": ["standard"]}}, "access": {}}}`
	storage, access := Lookup("object-storage"), Lookup("access")
	without, err := offers(t, declared)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []*Kind{storage, access} {
		if _, ok := without.Parameters(k, policy(t, everything)); ok {
			t.Errorf("%s is listed, and nobody offers it", k.Name)
		}
	}

	const cloud = `"placements": [{"name": "aws-eu", "provider": "aws", "account": "123456789012", "region": "eu-west-1", "residency": "eu", "environment": "production"}]`
	const bucket = `{"kind": "object-storage", "plan": "standard", "module": "aws", "placements": ["aws-eu"], "description": "30 days", "settings": {}}`
	const grant = `{"kind": "access", "module": %q, "placements": ["aws-eu"], "description": "", "settings": {}}`
	o, err := offers(t, fmt.Sprintf(`{%s, "offerings": [%s, `+grant+`]}`, cloud, bucket, "aws"))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := o.Parameters(storage, policy(t, everything)); !ok || !reflect.DeepEqual(p[0].Values, []string{"standard"}) {
		t.Errorf("the plans of a storage: %+v, %v", p, ok)
	}
	if _, ok := o.Parameters(storage, policy(t, `{"kinds": {"object-storage": {"values": {"plan": ["standard"]}}}}`)); ok {
		t.Error("a storage is listed for an agent without its placement")
	}
	if _, ok := o.Parameters(storage, policy(t, `{"placements": ["aws-eu"], "kinds": {"object-storage": {}}}`)); ok {
		t.Error("a storage is listed for an agent whose policy does not name its plan")
	}
	if _, ok := o.Parameters(access, policy(t, `{"kinds": {"access": {}}}`)); !ok {
		t.Error("an access needs the placement in the policy")
	}
	if _, ok := o.At(access, "aws", "aws-eu"); !ok {
		t.Error("no access is offered where the storage is")
	}
	if _, ok := o.At(access, "gcp", "aws-eu"); ok {
		t.Error("an access is offered for a storage of another module")
	}
	for name, offerings := range map[string]string{"no access": bucket, "an access of another module": bucket + ", " + fmt.Sprintf(grant, "gcp")} {
		if _, err := offers(t, fmt.Sprintf(`{%s, "offerings": [%s]}`, cloud, offerings)); err == nil || !strings.Contains(err.Error(), "nothing offers an access there") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An agent reads the plans that it can have, and nothing of the others.
func TestParametersOfAnAgent(t *testing.T) {
	o, err := offers(t, declared)
	if err != nil {
		t.Fatal(err)
	}
	k := Lookup("redis")
	for content, want := range map[string][]string{
		`{"kinds": {"redis": {}}}`:                                                         {"small", "medium"},
		`{"placements": ["local", "local-b"], "kinds": {"redis": {}}}`:                     {"small", "medium"},
		`{"kinds": {"redis": {"values": {"plan": ["tiny", "medium"]}}}}`:                   {"medium", "tiny"},
		`{"placements": ["local-b"], "kinds": {"redis": {"values": {"plan": ["tiny"]}}}}`:  {"tiny"},
		`{"placements": ["local-b"], "kinds": {"redis": {"values": {"plan": ["small"]}}}}`: nil,
		`{"kinds": {"kafka": {}}}`:                                                         nil,
	} {
		parameters, ok := o.Parameters(k, policy(t, content))
		if ok != (want != nil) || ok && !reflect.DeepEqual(parameters[0].Values, want) {
			t.Errorf("%s: %+v, %v", content, parameters, ok)
		}
		tiny := strings.HasSuffix(content, `"tiny"]}}}}`) || strings.Contains(content, `"tiny", `)
		if ok && (strings.HasSuffix(parameters[0].Description, "tiny: 64 MiB, 256 MiB of storage.") != tiny || (parameters[0].Minimum == 4) != tiny) {
			t.Errorf("%s: %+v", content, parameters[0])
		}
	}
	if !reflect.DeepEqual(k.Parameters[0].Values, []string{"small", "medium"}) || !reflect.DeepEqual(o.Plans(k), []string{"tiny"}) {
		t.Errorf("the kind has changed, %v, or the plans that are added are %v", k.Parameters[0].Values, o.Plans(k))
	}
}

func TestMaxAge(t *testing.T) {
	for said, want := range map[string]time.Duration{"": 26 * time.Hour, "10m": 10 * time.Minute, "168h": 168 * time.Hour} {
		p := Placement{Name: "a", Provider: "kubernetes", Environment: "x", EvidenceMaxAge: said}
		if faults := p.check(); len(faults) > 0 || p.MaxAge() != want {
			t.Errorf("%q: %v, %v", said, p.MaxAge(), faults)
		}
	}
}

// Every fault of a configuration has its message, and all of them are stated at once.
func TestFaultsOfOffers(t *testing.T) {
	placement := func(member string) string { return `{"placements": [{` + member + `}]}` }
	offering := func(member string) string {
		return `{"placements": [{"name": "local-b", "provider": "kubernetes", "environment": "development"}], "offerings": [` + member + `]}`
	}
	for configuration, want := range map[string]string{
		placement(`"name": "a", "provider": "aws", "account": "123456789012", "residency": "eu", "environment": "production"`):                                                                        `placement "a": region must have`,
		placement(`"name": "a", "provider": "aws", "account": "123456789012", "region": "eu-west-1", "environment": "production"`):                                                                    `placement "a": residency must have`,
		placement(`"name": "a", "provider": "aws", "account": "acme", "region": "eu-west-1", "residency": "eu", "environment": "production"`):                                                         `placement "a": account is not one of aws`,
		placement(`"name": "a", "provider": "gcp", "account": "123456789012", "region": "europe-west1", "residency": "eu", "environment": "production"`):                                              `placement "a": account is not one of gcp`,
		placement(`"name": "a", "provider": "azure", "environment": "production"`):                                                                                                                    `placement "a": provider must be`,
		placement(`"name": "a", "provider": "kubernetes"`):                                                                                                                                            `placement "a": environment must have`,
		placement(`"name": "a", "provider": "kubernetes", "region": "eu-west-1", "environment": "production"`):                                                                                        `placement "a": only a cloud has`,
		placement(`"name": "a", "provider": "kubernetes", "environment": "x", "evidence_max_age": "9m59s"`):                                                                                           `placement "a": evidence_max_age must be a time from 10m to 168h`,
		placement(`"name": "a", "provider": "kubernetes", "environment": "x", "evidence_max_age": "169h"`):                                                                                            `placement "a": evidence_max_age must be`,
		placement(`"name": "a", "provider": "kubernetes", "environment": "x", "evidence_max_age": "a day"`):                                                                                           `placement "a": evidence_max_age must be`,
		placement(`"name": "A", "provider": "kubernetes", "environment": "production"`):                                                                                                               `placement "A": name must have`,
		placement(`"name": "local", "provider": "aws", "account": "123456789012", "region": "eu-west-1", "residency": "eu", "environment": "x"`):                                                      `placement "local": its provider is kubernetes`,
		placement(`"name": "local", "provider": "kubernetes", "cluster": "other", "environment": "x"`):                                                                                                `placement "local": it is the cluster of a2p`,
		placement(`"name": "a", "provider": "kubernetes", "environment": "x"}, {"name": "a", "provider": "kubernetes", "environment": "x"`):                                                           `placement "a" is declared twice`,
		offering(`{"kind": "queue", "placements": ["local"]}`):                                                                                                                                        `offering queue: there is no such kind`,
		offering(`{"kind": "redis", "plan": "small", "description": "x", "placements": ["local"]}`):                                                                                                   `offering redis.small: this plan is in the code`,
		offering(`{"kind": "redis", "plan": "Tiny", "description": "x", "placements": ["local"]}`):                                                                                                    `offering redis.Tiny: plan must have`,
		offering(`{"kind": "redis", "description": "x", "placements": ["local"]}`):                                                                                                                    `offering redis: plan must have`,
		offering(`{"kind": "redis", "plan": "tiny", "placements": ["local"]}`):                                                                                                                        `offering redis.tiny has no description`,
		offering(`{"kind": "redis", "plan": "tiny", "description": "x"}`):                                                                                                                             `offering redis.tiny has no placements`,
		offering(`{"kind": "redis", "plan": "tiny", "description": "x", "placements": ["locla"]}`):                                                                                                    `offering redis.tiny: there is no placement "locla"`,
		offering(`{"kind": "redis", "plan": "tiny", "description": "x", "placements": ["local", "local"]}`):                                                                                           `offering redis.tiny names the placement local twice`,
		offering(`{"kind": "redis", "plan": "tiny", "description": "x", "placements": ["local"], "settings": {"key": "` + strings.Repeat("x", 65) + `"}}`):                                            `offering redis.tiny: the setting key has more than 64`,
		offering(`{"kind": "redis", "plan": "tiny", "description": "x", "placements": ["local"]}, {"kind": "redis", "plan": "tiny", "module": "other", "description": "x", "placements": ["local"]}`): `offering redis.tiny is declared twice`,
		offering(`{"kind": "namespace", "plan": "tiny", "placements": ["local"]}`):                                                                                                                    `offering namespace.tiny: namespace has no plans`,
		offering(`{"kind": "attachment", "module": "argocd", "placements": ["local"]}, {"kind": "attachment", "module": "argocd", "placements": ["local-b", "local"]}`):                               `offering attachment is declared twice`,
		// Services that could be made there and not be used.
		offering(`{"kind": "redis", "plan": "tiny", "description": "x", "placements": ["local-b"]}`): `offering redis.tiny: redis could be made in local-b and not be used, for nothing offers an attachment there`,
	} {
		_, err := offers(t, configuration)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s:\n%v\nwant %s", configuration, err, want)
		}
	}
	_, err := offers(t, `{"placements": [{"name": "a", "provider": "azure", "environment": "x"}], "offerings": [{"kind": "queue"}]}`)
	if err == nil || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("two faults: %v", err)
	}
	// An attachment by another module in the same placement is another way to use a service.
	if _, err := offers(t, offering(`{"kind": "attachment", "module": "argocd", "placements": ["local-b"]}, {"kind": "attachment", "module": "other", "placements": ["local-b"]}`)); err != nil {
		t.Error(err)
	}
}

// What a policy names beside the code is said to whoever sets it.
func TestForeign(t *testing.T) {
	p := policy(t, `{"placements": ["locla"], "kinds": {"redis": {"values": {"plan": ["small", "tiny"]}}, "namespace": {}}}`)
	if !reflect.DeepEqual(p.Foreign(), []string{"redis.tiny"}) || !reflect.DeepEqual(p.Opened(), []string{"locla"}) {
		t.Errorf("%v, %v", p.Foreign(), p.Opened())
	}
	if p := policy(t, `{"kinds": {"cache": {}}}`); p.Foreign() != nil || !reflect.DeepEqual(p.Opened(), []string{Local}) {
		t.Errorf("%v, %v", p.Foreign(), p.Opened())
	}
}
