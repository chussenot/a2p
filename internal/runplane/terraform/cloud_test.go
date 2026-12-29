package terraform

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

const serviceUID = "cap-3f9a1c20b7e400000000000000000000"

var settingsOnAWS = map[string]capacity.Settings{
	"object-storage": {Offering: capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30}},
	"access":         {Offering: capacity.Parameters{"root_module": 1}, Service: serviceUID},
}

// audience is that of a pool for the pods of a cluster that is not in Google Cloud.
const audience = "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters/providers/a2p-dev"

var settingsOnGCP = map[string]capacity.Settings{
	"object-storage": {Offering: capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30, "soft_delete_days": 7}, Placement: jsontext.Value(`{"audience":"` + audience + `"}`)},
	"access":         {Offering: capacity.Parameters{"root_module": 1}, Service: serviceUID, Placement: jsontext.Value(`{"audience":"` + audience + `"}`)},
}

func TestConformanceOnGCP(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return NewGCP(g, o) }, settingsOnGCP)
}

// onGoogle is onAWS in a project.
func onGoogle(kind, name string) runplane.Look {
	l, settings := onAWS(kind, name, true), settingsOnGCP[kind]
	l.Placement, l.Settings = capacity.Placement{Name: "gcp-dev-eu", Provider: "gcp", Account: "a2p-dev", Region: "europe-west1"}, &settings
	return l
}

func TestFilesOnGCP(t *testing.T) {
	m, o := NewGCP(nil, nil), onGoogle("access", "encoder").Order
	content, err := m.Render(o)
	want := fmt.Sprintf(`{"format": 2, "kind": "access", "name": "encoder", "uid": %q, "owner": %q, "service_uid": %q,
		"target": {"account": "a2p-dev", "region": "europe-west1", "audience": %q},
		"parameters": {"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-only"}, "settings": {"root_module": 1}}`,
		runplanetest.UID, runplanetest.Owner, serviceUID, audience)
	if err != nil || !runplanetest.SameJSON(content, []byte(want)) || m.File(o) != "capacity/terraform-gcp/gcp-dev-eu/access/encoder.json" {
		t.Errorf("%s has %s, %v", m.File(o), content, err)
	}
	r, err := ReadRequest(Directory("terraform-gcp", "gcp-dev-eu"), m.File(o), content)
	if err != nil || r.Target == nil {
		t.Fatalf("read as %+v, %v", r, err)
	}
	for pool, trusted := range map[string]bool{
		"projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters": true,
		"projects/123456789012/locations/global/workloadIdentityPools/a2p":          false,
		"projects/999999999999/locations/global/workloadIdentityPools/a2p-clusters": false,
		"": false,
	} {
		if r.Target.Trusts(pool) != trusted {
			t.Errorf("the pool %q: %v", pool, !trusted)
		}
	}
	gke := Target{Audience: "a2p-dev.svc.id.goog"}
	if !gke.Trusts("projects/123456789012/locations/global/workloadIdentityPools/a2p-dev.svc.id.goog") || gke.Trusts("projects/1/locations/global/workloadIdentityPools/x-a2p-dev.svc.id.goog") || gke.Trusts("") {
		t.Error("the pool of GKE is not told from others")
	}
	// Neither a file without the pool is one that a2p wrote, nor one for AWS with it.
	at := o
	at.Owner, at.UID, at.Parameters, at.Settings = "", "", nil, nil
	for _, other := range []string{"", "https://example.com"} {
		if _, err := m.Parse(at, []byte(strings.Replace(string(content), audience, other, 1))); err == nil {
			t.Errorf("a file with the audience %q was read", other)
		}
	}
	aws := onAWS("access", "encoder", true).Order
	content, _ = NewAWS(nil, nil).Render(aws)
	aws.Owner, aws.UID, aws.Parameters, aws.Settings = "", "", nil, nil
	if _, err := NewAWS(nil, nil).Parse(aws, []byte(strings.Replace(string(content), `"region"`, `"audience": "`+audience+`", "region"`, 1))); err == nil {
		t.Error("a file for AWS with an audience of Google Cloud was read")
	}
}

func TestConformanceOnAWS(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return NewAWS(g, o) }, settingsOnAWS)
}

// onAWS is a question about a Capacity in an account.
func onAWS(kind, name string, onMain bool) runplane.Look {
	settings := settingsOnAWS[kind]
	l := runplane.Look{
		Order: runplane.Order{
			Kind: capacity.Lookup(kind), Name: name, UID: runplanetest.UID, Format: 2, Owner: runplanetest.Owner,
			Placement: capacity.Placement{Name: "aws-dev-eu", Provider: "aws", Account: "111122223333", Region: "eu-west-1"}, Settings: &settings,
		},
		OnMain: onMain, Accepted: sha(accepted), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if l.Parameters = (capacity.Parameters{"plan": "standard"}); kind == "access" {
		l.Parameters = capacity.Parameters{"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-only"}
	}
	return l
}

func TestFilesOnAWS(t *testing.T) {
	m := NewAWS(nil, nil)
	o := onAWS("access", "encoder", true).Order
	content, err := m.Render(o)
	want := fmt.Sprintf(`{"format": 2, "kind": "access", "name": "encoder", "uid": %q, "owner": %q, "service_uid": %q, "target": {"account": "111122223333", "region": "eu-west-1"},
		"parameters": {"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-only"}, "settings": {"root_module": 1}}`, runplanetest.UID, runplanetest.Owner, serviceUID)
	if err != nil || !runplanetest.SameJSON(content, []byte(want)) || m.File(o) != "capacity/terraform-aws/aws-dev-eu/access/encoder.json" {
		t.Errorf("%s has %s, %v", m.File(o), content, err)
	}
	// What the program of the jobs reads is what a2p writes.
	if r, err := ReadRequest(Directory("terraform-aws", "aws-dev-eu"), m.File(o), content); err != nil || r.ServiceUID != serviceUID || r.Target == nil || r.Target.Account != "111122223333" {
		t.Errorf("read as %+v, %v", r, err)
	}
	// A file that says another account than the placement has is none that a2p wrote.
	at := o
	at.Owner, at.UID, at.Parameters, at.Settings = "", "", nil, nil
	if _, err := m.Parse(at, []byte(strings.Replace(string(content), "111122223333", "999999999999", 1))); err == nil {
		t.Error("a file for another account was read")
	}
}

// The names are those that terraform/modules/aws gives: terraform/tests/ has the same.
func TestConnectionsOnAWS(t *testing.T) {
	m := NewAWS(nil, nil)
	storage, access := onAWS("object-storage", "stems", true).Order, onAWS("access", "encoder", true).Order
	storage.UID, access.UID = serviceUID, "cap-77b0e4159c2d00000000000000000000"
	for _, tt := range []struct {
		order runplane.Order
		want  string
	}{
		{storage, `{"interface": "s3", "attributes": {"bucket": "a2p-os-stems-3f9a1c20b7e4", "region": "eu-west-1"}}`},
		{access, `{"interface": "aws-role", "attributes": {"role_arn": "arn:aws:iam::111122223333:role/a2p/aws-dev-eu/a2p-acc-encoder-77b0e4159c2d", "audience": "sts.amazonaws.com"}}`},
	} {
		if got, err := json.Marshal(m.Connection(tt.order)); err != nil || !runplanetest.SameJSON(got, []byte(tt.want)) {
			t.Errorf("%s, %v, want %s", got, err, tt.want)
		}
	}
	m = NewGCP(nil, nil)
	bucket, principal := onGoogle("object-storage", "stems").Order, onGoogle("access", "encoder").Order
	bucket.UID = serviceUID
	for want, order := range map[string]runplane.Order{
		`{"interface": "gcs", "attributes": {"bucket": "a2p-os-stems-3f9a1c20b7e4"}}`:    bucket,
		`{"interface": "gcp-principal", "attributes": {"audience": "` + audience + `"}}`: principal,
	} {
		if got, err := json.Marshal(m.Connection(order)); err != nil || !runplanetest.SameJSON(got, []byte(want)) {
			t.Errorf("%s, %v, want %s", got, err, want)
		}
	}
	if principal.Settings = nil; m.Connection(principal) != nil {
		t.Error("an access whose pool nobody knows has a connection")
	}
	m = NewAWS(nil, nil)
	if storage.UID = ""; m.Connection(storage) != nil {
		t.Error("the bucket of a Capacity without an id has a name")
	}
	storage.UID, storage.Placement = serviceUID, capacity.Placement{Name: "aws-dev-eu"}
	if m.Connection(storage) != nil {
		t.Error("something is known of a placement that the configuration does not have")
	}
}

func TestOfferingOnAWS(t *testing.T) {
	place := capacity.Placement{Name: "aws-dev-eu", Provider: "aws", Account: "111122223333", Region: "eu-west-1"}
	for name, tt := range map[string]struct {
		kind     string
		settings capacity.Parameters
		want     string
	}{
		"storage":            {"object-storage", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 365}, ""},
		"access":             {"access", capacity.Parameters{"root_module": 1}, ""},
		"no days":            {"object-storage", capacity.Parameters{"root_module": 1}, "expire_noncurrent_days"},
		"no day":             {"object-storage", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 0}, "from 1 to 365"},
		"more than a year":   {"object-storage", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 366}, "from 1 to 365"},
		"days of an access":  {"access", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30}, "no setting expire_noncurrent_days for the kind access"},
		"a role to be taken": {"access", capacity.Parameters{"root_module": 1, "role_arn": "arn"}, "no setting role_arn"},
	} {
		faults := fmt.Sprint(NewAWS(nil, nil).CheckOffering(capacity.Offering{Kind: tt.kind, Settings: tt.settings}, []capacity.Placement{place}))
		if tt.want == "" && faults != "[]" || !strings.Contains(faults, tt.want) {
			t.Errorf("%s: %s, want %q", name, faults, tt.want)
		}
	}
}

func TestOfferingOnGCP(t *testing.T) {
	member := func(audience string) map[string]jsontext.Value {
		return map[string]jsontext.Value{"terraform-gcp": jsontext.Value(`{"audience": "` + audience + `"}`)}
	}
	good := capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30, "soft_delete_days": 7}
	for name, tt := range map[string]struct {
		kind     string
		settings capacity.Parameters
		member   map[string]jsontext.Value
		want     string
	}{
		"storage":            {"object-storage", good, member(audience), ""},
		"access on GKE":      {"access", capacity.Parameters{"root_module": 1}, member("a2p-dev.svc.id.goog"), ""},
		"no soft delete":     {"object-storage", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30}, member(audience), "soft_delete_days must be a number of days from 7 to 90"},
		"too little of it":   {"object-storage", capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30, "soft_delete_days": 6}, member(audience), "from 7 to 90"},
		"no member":          {"access", capacity.Parameters{"root_module": 1}, nil, "the member terraform-gcp of the placement gcp-dev-eu: audience must be"},
		"another audience":   {"access", capacity.Parameters{"root_module": 1}, member("sts.amazonaws.com"), "audience must be"},
		"more in the member": {"access", capacity.Parameters{"root_module": 1}, map[string]jsontext.Value{"terraform-gcp": jsontext.Value(`{"audience": "a2p-dev.svc.id.goog", "role": "owner"}`)}, "audience must be"},
	} {
		place := capacity.Placement{Name: "gcp-dev-eu", Provider: "gcp", Account: "a2p-dev", Region: "europe-west1", Modules: tt.member}
		faults := fmt.Sprint(NewGCP(nil, nil).CheckOffering(capacity.Offering{Kind: tt.kind, Settings: tt.settings}, []capacity.Placement{place}))
		if tt.want == "" && faults != "[]" || !strings.Contains(faults, tt.want) {
			t.Errorf("%s: %s, want %q", name, faults, tt.want)
		}
	}
}

// about makes a document one about the Capacity of onAWS, with these states of its resources.
func about(l runplane.Look, from, revision int, outcome string, states map[string]string, change ...func(*Document)) string {
	d := Document{
		Schema: 1, UID: l.UID, Capacity: capacity.ID(l.Kind.Name, l.Name), Module: "terraform-aws", Placement: l.Placement.Name, Revision: sha(revision),
		Action: "apply", Outcome: outcome, BeganAt: at(from), EndedAt: at(from + 1), Resources: []DocumentResource{},
	}
	for _, name := range []string{"aws_s3_bucket", "aws_s3_bucket_public_access_block", "aws_iam_role"} {
		if state, there := states[name]; there {
			r := DocumentResource{Type: name, Name: "this", State: capacity.ResourceState(strings.TrimSuffix(state, " broken")), Health: "working"}
			if r.State == capacity.Absent {
				r.Health = ""
			} else if strings.HasSuffix(state, " broken") {
				r.Health = "broken"
			}
			d.Resources = append(d.Resources, r)
		}
	}
	if outcome == "failed" {
		d.Message = "BucketNotEmpty"
	}
	for _, f := range change {
		f(&d)
	}
	content, _ := json.Marshal(d)
	return string(content)
}

// What a2p says of what it cannot see: the phase, its reason and the minute of the evidence.
func TestEvidenceOnAWS(t *testing.T) {
	fine := map[string]string{"aws_s3_bucket": "matching", "aws_s3_bucket_public_access_block": "matching"}
	open := map[string]string{"aws_s3_bucket": "matching", "aws_s3_bucket_public_access_block": "different"}
	gone := map[string]string{"aws_s3_bucket": "absent", "aws_s3_bucket_public_access_block": "absent"}
	left := map[string]string{"aws_s3_bucket": "different"}
	on, off := onAWS("object-storage", "stems", true), onAWS("object-storage", "stems", false)
	run := func(source, job, status string, from int, says string) ran {
		return ran{source: source, commit: 10, job: job + " aws-dev-eu", status: status, from: from, to: from + 2, says: says}
	}
	apply := func(status string, says string) ran { return run("push", "apply", status, 1, says) }
	runs := ran{source: "push", commit: 10, job: "apply aws-dev-eu", status: "running", from: 1}
	refresh := func(says string) ran { return run("schedule", "refresh", "success", 9, says) }
	finish := func(says string) ran { return run("schedule", "finish", "success", 9, says) }
	for name, tt := range map[string]struct {
		look runplane.Look
		all  []ran
		want string
	}{
		"no pipeline":                          {on, nil, "provisioning awaiting_execution"},
		"it runs":                              {on, []ran{runs}, "provisioning executing"},
		"applied":                              {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine))}, "ready observed 2"},
		"applied, and does not work":           {on, []ran{apply("success", about(on, 1, 10, "succeeded", map[string]string{"aws_s3_bucket": "matching broken"}))}, "degraded provider_error 2"},
		"applied, a later look agrees":         {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine)), refresh(about(on, 9, 11, "succeeded", fine))}, "ready observed 10"},
		"applied, then opened to the public":   {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine)), refresh(about(on, 9, 11, "succeeded", open))}, "drifted differs_from_main 10"},
		"applied, then deleted":                {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine)), refresh(about(on, 9, 11, "succeeded", gone))}, "drifted differs_from_main 10"},
		"applied, a later look failed":         {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine)), refresh(about(on, 9, 11, "failed", nil))}, "ready observed 2"},
		"applied, the look is of before":       {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine)), refresh(about(on, 9, 9, "succeeded", open))}, "ready observed 2"},
		"the look began before the apply":      {on, []ran{apply("success", about(on, 8, 10, "succeeded", fine)), refresh(about(on, 9, 11, "succeeded", open))}, "ready observed 9"},
		"by the module of the cluster":         {on, []ran{apply("success", about(on, 1, 10, "succeeded", fine, func(d *Document) { d.Module = "terraform" }))}, "unknown execution_unknown"},
		"failed halfway":                       {on, []ran{apply("failed", about(on, 1, 10, "failed", open))}, "failed partially_applied 2"},
		"failed before it looked":              {on, []ran{apply("failed", about(on, 1, 10, "failed", nil))}, "failed execution_failed 2"},
		"killed":                               {on, []ran{apply("failed", "")}, "failed execution_failed"},
		"killed, a later look finds all":       {on, []ran{apply("failed", ""), refresh(about(on, 9, 11, "succeeded", fine))}, "ready observed 10"},
		"failed, a later look finds the half":  {on, []ran{apply("failed", about(on, 1, 10, "failed", nil)), refresh(about(on, 9, 11, "succeeded", open))}, "failed partially_applied 10"},
		"release merged":                       {off, nil, "releasing awaiting_execution"},
		"release runs":                         {off, []ran{runs}, "releasing executing"},
		"released":                             {off, []ran{apply("success", about(off, 1, 10, "succeeded", nil, over))}, "released resources_gone"},
		"not empty":                            {off, []ran{apply("failed", about(off, 1, 10, "failed", left))}, "failed release_failed 2"},
		"not empty, tried again":               {off, []ran{apply("failed", about(off, 1, 10, "failed", left)), finish(about(off, 9, 11, "failed", left))}, "failed release_failed 10"},
		"not empty, ended by the schedule":     {off, []ran{apply("failed", about(off, 1, 10, "failed", left)), finish(about(off, 9, 11, "succeeded", nil, over))}, "released resources_gone"},
		"release killed: nobody knows the end": {off, []ran{apply("failed", "")}, "failed release_failed"},
		"release that had no session":          {off, []ran{apply("failed", about(off, 1, 10, "failed", nil))}, "failed release_failed 2"},
	} {
		t.Run(name, func(t *testing.T) {
			g, o := &pipelines{all: tt.all}, &runplanetest.Objects{}
			e, err := NewAWS(g, o).Observe(t.Context(), tt.look)
			action := capacity.Create
			if !tt.look.OnMain {
				action = capacity.Release
			}
			status, _ := capacity.Decide(capacity.Facts{OnMain: tt.look.OnMain, Action: action, State: capacity.Merged, Execution: e.Execution, ExecutionMessage: e.Message, Resources: e.Resources})
			got := status.Phase + " " + status.Reason
			if !e.At.IsZero() {
				got += fmt.Sprint(" ", e.At.Minute())
			}
			if err != nil || got != tt.want {
				t.Errorf("%s (%+v), %v, want %s", got, e, err, tt.want)
			}
			if g.calls > 8 || len(o.Asked) > 0 {
				t.Errorf("%d calls, and %v", g.calls, o.Asked)
			}
		})
	}
	// Before anything was merged, and when a file from before a2p's records was here, nothing can be in the way of another.
	for _, change := range []func(*runplane.Look){func(l *runplane.Look) { l.Accepted = "" }, func(l *runplane.Look) { l.UID = "" }} {
		l := off
		change(&l)
		if e, err := NewAWS(&pipelines{}, nil).Observe(t.Context(), l); err != nil || !reflect.DeepEqual(e, runplane.Evidence{Resources: []capacity.Resource{}}) {
			t.Errorf("%+v, %v", e, err)
		}
	}
}

// A grant is only as good as the namespace that it names, which is read live.
func TestNamespaceOfAnAccess(t *testing.T) {
	held := map[string]string{"aws_iam_role": "matching"}
	namespace := func(owner string) string {
		return fmt.Sprintf(`{"metadata": {"annotations": {"a2p.chussenot.github.io/owner": %q}}}`, owner)
	}
	for name, tt := range map[string]struct {
		onMain  bool
		cluster *runplanetest.Objects
		want    string
		says    string
	}{
		"of its owner":           {true, &runplanetest.Objects{Answer: namespace(runplanetest.Owner)}, "ready observed", "Every resource"},
		"of another agent":       {true, &runplanetest.Objects{Answer: namespace("agt-ffffffffffffffffffffffffffffffff")}, "drifted differs_from_main", "belongs to another agent"},
		"gone":                   {true, &runplanetest.Objects{}, "drifted differs_from_main", "is gone"},
		"the cluster is silent":  {true, &runplanetest.Objects{Err: fmt.Errorf("silent")}, "unknown kubernetes_unavailable", ""},
		"released, and it lives": {false, &runplanetest.Objects{Answer: namespace(runplanetest.Owner)}, "released resources_gone", ""},
	} {
		l := onAWS("access", "encoder", tt.onMain)
		says := about(l, 1, 10, "succeeded", held)
		if !tt.onMain {
			says = about(l, 1, 10, "succeeded", nil, over)
		}
		e, err := NewAWS(&pipelines{all: []ran{{source: "push", commit: 10, job: "apply aws-dev-eu", status: "success", from: 1, to: 3, says: says}}}, tt.cluster).Observe(t.Context(), l)
		action := capacity.Create
		if !tt.onMain {
			action = capacity.Release
		}
		s, _ := capacity.Decide(capacity.Facts{OnMain: tt.onMain, Action: action, State: capacity.Merged, Execution: e.Execution, Resources: e.Resources})
		if err != nil || s.Phase+" "+s.Reason != tt.want || !strings.Contains(s.Conditions[2].Message, tt.says) {
			t.Errorf("%s: %+v, %v, want %s", name, s, err, tt.want)
		}
		if asked := fmt.Sprint(tt.cluster.Asked); tt.onMain && asked != "[/api/v1/namespaces/a2p-ns-team-a]" || !tt.onMain && asked != "[]" {
			t.Errorf("%s: asked %s", name, asked)
		}
	}
	// Evidence that got too old says nothing, however the namespace is.
	s, _ := capacity.Decide(capacity.Facts{OnMain: true, Execution: capacity.Executed, EvidenceOld: true, EvidenceAt: time.Now(), Resources: []capacity.Resource{{State: capacity.Matching, Health: capacity.Working}}})
	if s.Phase != capacity.Unknown || s.Reason != "evidence_stale" {
		t.Errorf("%+v", s)
	}
}
