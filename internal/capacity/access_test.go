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
