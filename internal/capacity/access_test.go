package capacity

import (
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestParametersOfAnObjectStorage(t *testing.T) {
	k := Lookup("object-storage")
	for body, want := range map[string]string{
		`{"plan": "standard"}`: "",
		`{"plan": "other"}`:    "$.parameters.plan plan must be one that is listed for you",
		`{}`:                   "$.parameters.plan plan is required",
		`{"plan": "standard", "region": "eu-west-1"}`:   "$.parameters.region not a parameter of object-storage",
		`{"plan": "standard", "encryption": "aws:kms"}`: "$.parameters.encryption not a parameter of object-storage",
	} {
		_, problems := k.Check("2027-01-01", raw(t, body), "standard")
		if got := said(problems); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
	if k.In("2026-12-25") || Lookup("access").In("2026-12-25") {
		t.Error("a former version has a kind of 2027-01-01")
	}
	if problems := k.ChangesImmutable(Parameters{"plan": "standard"}, Parameters{"plan": "longer"}); len(problems) != 1 {
		t.Errorf("the plan can be changed: %v", problems)
	}
}

func said(problems []Problem) string {
	var all []string
	for _, p := range problems {
		all = append(all, p.Path+" "+p.Content)
	}
	return strings.Join(all, ", ")
}

func TestParametersOfAnAccess(t *testing.T) {
	k := Lookup("access")
	good := Parameters{"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-only"}
	if err := k.Fits(good); err != nil {
		t.Fatal(err)
	}
	for name, values := range map[string][]string{
		"service":         {"redis.orders", "object-storage", "object-storage.", "access.x", "namespace.team-a", "bucket.x"},
		"namespace":       {"", "Team", "a-", "namespace.team-a"},
		"service_account": {"", "a.b", "A", "-a", "a-", "a/b", "*", strings.Repeat("a", 64)},
		"role":            {"", "admin", "read"},
	} {
		for _, value := range values {
			p := maps.Clone(good)
			p[name] = value
			if err := k.Fits(p); err == nil || !strings.HasPrefix(err.Error(), "$.parameters."+name+":") {
				t.Errorf("%s %q: %v", name, value, err)
			}
		}
	}
	for _, value := range []string{"default", "0", strings.Repeat("a", 63)} {
		p := maps.Clone(good)
		p["service_account"] = value
		if err := k.Fits(p); err != nil {
			t.Errorf("service_account %q: %v", value, err)
		}
	}
	other := Parameters{"service": "object-storage.x", "namespace": "x", "service_account": "x", "role": "read-write"}
	if problems := k.ChangesImmutable(good, other); len(problems) != 3 {
		t.Errorf("a change can change more than the role: %v", problems)
	}
	want := []Reference{{"service", Lookup("object-storage"), "stems"}, {"namespace", Lookup("namespace"), "team-a"}}
	if got := k.References(good); !reflect.DeepEqual(got, want) {
		t.Errorf("it names %v", got)
	}
	// An attachment cannot name a storage.
	if err := Attachment.Fits(Parameters{"service": "object-storage.stems", "namespace": "team-a", "alias": "x", "rotation": 1}); err == nil {
		t.Error("a storage can be attached")
	}
}

// Google's limits are those of its cloud alone, and the longest names that fit are taken.
func TestWhatAProviderRefuses(t *testing.T) {
	refused := func(provider, kind, name string, p Parameters) string {
		if refuses := Lookup(kind).On(provider).Refuses; refuses != nil {
			return said(refuses(name, p))
		}
		return ""
	}
	for name, want := range map[string]bool{"google": true, "my-g00gle-files": true, "go0gle": true, "goggles": false, "goo-gle": false, "stems": false} {
		if got := refused("gcp", "object-storage", name, nil); (got != "") != want || want && !strings.HasPrefix(got, "$.name ") {
			t.Errorf("%s: %q", name, got)
		}
	}
	names := func(namespace, account int) Parameters {
		return Parameters{"namespace": strings.Repeat("n", namespace), "service_account": strings.Repeat("s", account)}
	}
	if got := refused("gcp", "access", "x", names(40, 57)); got != "" {
		t.Errorf("97 characters: %s", got)
	}
	if got := refused("gcp", "access", "x", names(40, 58)); !strings.Contains(got, "at most 97 characters") {
		t.Errorf("98 characters: %q", got)
	}
	if got := refused("aws", "object-storage", "google", nil) + refused("aws", "access", "x", names(40, 63)); got != "" {
		t.Errorf("AWS has no such limits: %s", got)
	}
	// The number is what Google leaves of 127 for the names of a pool of its own.
	if n := len("system:serviceaccount:" + Lookup("namespace").ResourceName("n") + ":s"); n-2 != 127-longestSubject {
		t.Errorf("%d characters are not the names'", n-2)
	}
}
