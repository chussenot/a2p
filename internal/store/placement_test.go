package store_test

import (
	"encoding/json/jsontext"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

// aws is a placement beside that of the code.
var aws = capacity.Placement{Name: "eu-aws", Provider: "aws", Account: "123456789012", Region: "eu-west-1", Residency: "eu", Environment: "test"}

// The name of a placement stands for the place of the first Capacity in it, also after that ended.
func TestPlacementStandsForOnePlace(t0 *testing.T) {
	t := newRequestTest(t0)
	declared := func(p capacity.Placement) error {
		return store.CheckPlacements(t.Context(), t.server, map[string]capacity.Placement{"local": local, p.Name: p})
	}
	moved := aws
	moved.Account = "999999999999"
	if err := declared(moved); err != nil {
		t.Errorf("before the first Capacity: %v", err)
	}
	a := t.ask(t.alice, capacity.Create, "team-a")
	a.Placement = aws
	r := t.accept(a)
	if want := (capacity.Way{Module: "terraform", Format: 1, Placement: "eu-aws"}); r.Way != want {
		t.Errorf("the way is %v, want %v", r.Way, want)
	}
	t.sql("UPDATE capacity SET ended_at = now()")
	if err := declared(aws); err != nil {
		t.Error(err)
	}
	region, provider, cluster := aws, aws, aws
	region.Region, provider.Provider, cluster.Cluster = "eu-west-3", "gcp", "other"
	for _, p := range []capacity.Placement{moved, region, provider, cluster} {
		if err := declared(p); err == nil || !strings.Contains(err.Error(), "eu-aws stands for the provider aws, account 123456789012, region eu-west-1") {
			t.Errorf("declared as %+v: %v", p, err)
		}
		b := t.ask(t.alice, capacity.Create, "team-b")
		b.Placement = p
		before := everything(t.T, t.admin)
		if _, accepted, err := store.Accept(t.Context(), t.server, b); accepted || err == nil || !strings.Contains(err.Error(), "stands for") {
			t.Errorf("accepted in %+v: %v", p, err)
		}
		if everything(t.T, t.admin) != before {
			t.Error("something was recorded")
		}
	}
	b := t.ask(t.alice, capacity.Create, "team-c")
	b.Placement = capacity.Placement{Name: "far", Provider: "kubernetes", Cluster: "other", Environment: "test"}
	t.accept(b)
	if err := declared(b.Placement); err != nil {
		t.Error(err)
	}
	if err := declared(capacity.Placement{Name: "far", Provider: "kubernetes"}); err == nil || !strings.Contains(err.Error(), "far stands for the provider kubernetes, cluster other") {
		t.Errorf("without its cluster: %v", err)
	}
	// What a residency or an environment is called is not the place.
	aws := aws
	aws.Residency, aws.Environment = "france", "production"
	if err := declared(aws); err != nil {
		t.Error(err)
	}
}

// What was decided is delivered as it was recorded, and an administrator's release has it too.
func TestSettingsAreRecorded(t0 *testing.T) {
	t := newRequestTest(t0)
	want := &capacity.Settings{
		Offering:  capacity.Parameters{"memory_mib": 64, "note": "a \"b\""},
		Placement: jsontext.Value(`{"revision": "main"}`),
		Service:   "cap-1",
	}
	a := t.ask(t.alice, capacity.Create, "team-a")
	a.Settings = want
	t.accept(a)
	t.leaseEnds()
	r := t.lease(t.other, project, "")
	if r == nil || !reflect.DeepEqual(r.Settings, want) {
		t.Fatalf("delivered with %+v, want %+v", r, want)
	}
	t.deliver(r, seen(r, 1, capacity.Merged, 0))
	if _, err := store.ReleaseCapacity(t.Context(), t.admin, "namespace.team-a"); err != nil {
		t.Fatal(err)
	}
	release, err := store.LatestRequest(t.Context(), t.server, "namespace", "team-a")
	if err != nil || release.Action != capacity.Release || !reflect.DeepEqual(release.Settings, want) || release.PreviousParameters["size"] != "small" {
		t.Errorf("the release has %+v, %v", release, err)
	}
	for _, wrong := range []string{`[]`, `{"offering": {"a": [1]}}`, `{"offering": {"a": 1.5}}`, `{"service": {}}`} {
		if _, err := t.admin.Exec(t.Context(), "UPDATE request SET settings = $1::text::jsonb", wrong); err == nil || !strings.Contains(err.Error(), "request_settings") {
			t.Errorf("%s: %v", wrong, err)
		}
	}
}

// A Capacity in a placement that a server does not have is left to one that does.
func TestWorkByPlacement(t0 *testing.T) {
	t := newRequestTest(t0)
	a := t.ask(t.alice, capacity.Create, "team-a")
	a.Placement = aws
	r := t.accept(a)
	t.leaseEnds()
	if taken := t.lease(t.server, project, ""); taken != nil {
		t.Errorf("a server without the placement took %+v", taken)
	}
	if taken := t.lease(t.server, project, r.ID); taken != nil {
		t.Errorf("by its id it took %+v", taken)
	}
	t.sql("UPDATE capacity SET next_observation_at = now()")
	if o, err := store.LeaseObservation(t.Context(), t.server, ways); err != nil || o != nil {
		t.Errorf("it observes %+v, %v", o, err)
	}
	with := capacity.Ways{Formats: ways.Formats, Placements: map[string]capacity.Place{"eu-aws": aws.Place(), "local": {Provider: "kubernetes"}}}
	if taken, err := store.Lease(t.Context(), t.other, project, "", with); err != nil || taken == nil || taken.ID != r.ID {
		t.Errorf("the other one took %+v, %v", taken, err)
	}
	if o, err := store.LeaseObservation(t.Context(), t.other, with); err != nil || o == nil || o.Placement != "eu-aws" {
		t.Errorf("the other one observes %+v, %v", o, err)
	}
}

// The service of an attachment was released, and another one has its name, while the server read GitLab: it
// can be in another placement.
func TestServiceReplacedMeanwhile(t0 *testing.T) {
	t := newRequestTest(t0)
	former := t.has(t.alice, "redis", "orders")
	t.has(t.alice, "namespace", "team-a")
	a := t.attach(t.alice, "x", "orders", "team-a", "cache")
	t.sql("UPDATE capacity SET ended_at = now() WHERE uid = '" + former.CapacityUID + "'")
	t.has(t.alice, "redis", "orders")
	t.fails(a, store.ErrReadAgain)
	if _, _, err := store.Accept(t.Context(), t.server, t.attach(t.alice, "x", "orders", "team-a", "cache")); err != nil {
		t.Error(err)
	}
}
