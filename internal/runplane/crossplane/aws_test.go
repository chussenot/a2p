package crossplane

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

const place = `{"project":"a2p-aws-eu","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"main"}`

var (
	uidOfShop    = "cap-" + strings.Repeat("1", 32)
	uidOfWeb     = "cap-" + strings.Repeat("2", 32)
	uidOfRefused = "cap-" + strings.Repeat("6", 32)

	settingsOnAWS = map[string]capacity.Settings{
		storages: {Placement: json.RawMessage(place), Offering: capacity.Parameters{expiry: 30}},
		"access": {Placement: json.RawMessage(place), Service: uidOfShop},
	}
)

func TestConformanceOnAWS(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return NewAWS(g, o) }, settingsOnAWS)
}

// onAWS is a question about one of the Capacities of testdata/.
func onAWS(kind, name, uid string, onMain bool) runplane.Look {
	settings := settingsOnAWS[kind]
	l := runplane.Look{
		Order: runplane.Order{
			Kind: capacity.Lookup(kind), Name: name, UID: uid, Format: 2, Owner: "alice", Settings: &settings,
			Placement:  capacity.Placement{Name: "aws-eu", Provider: "aws", Account: "123456789012", Region: "eu-west-1"},
			Parameters: capacity.Parameters{"plan": "standard"},
		},
		OnMain: onMain, Accepted: strings.Repeat("a", 40), Log: slog.New(slog.DiscardHandler),
	}
	if kind == "access" {
		l.Parameters = capacity.Parameters{"service": "object-storage.shop", "namespace": "team-a", "service_account": "shop", "role": "read-only"}
	}
	return l
}

// cluster has objects by their path in the API.
type cluster map[string]map[string]any

func (c cluster) Get(_ context.Context, path string, into any) (bool, error) {
	object, there := c[path]
	if !there {
		return false, nil
	}
	content, err := json.Marshal(object)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(content, into)
}

// of is the managed resource of a kind, for a test to change.
func (c cluster) of(kind string) map[string]any {
	for _, object := range c {
		if object["kind"] == kind {
			return object
		}
	}
	return nil
}

// at is a member inside of objects.
func at(object any, names ...string) map[string]any {
	for _, name := range names {
		object = object.(map[string]any)[name]
	}
	return object.(map[string]any)
}

// condition sets one of an object of Crossplane.
func condition(object map[string]any, kind, status string, change map[string]any) {
	all, _ := at(object, "status")["conditions"].([]any)
	for _, c := range all {
		if c := c.(map[string]any); c["type"] == kind {
			c["status"] = status
			maps.Copy(c, change)
		}
	}
}

// recorded is a cluster with what the providers 2.11.0 said of a simulated AWS (design, "What was tried"), and with what
// Argo CD would say of the same. The ids were shorter there.
func recorded(t *testing.T, file string, l runplane.Look) cluster {
	t.Helper()
	content, err := os.ReadFile("testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	for _, digit := range []string{"1", "2", "6"} {
		content = []byte(strings.ReplaceAll(string(content), `"cap-`+strings.Repeat(digit, 21)+`"`, `"cap-`+strings.Repeat(digit, 32)+`"`))
	}
	var objects []map[string]any
	if err := json.Unmarshal(content, &objects); err != nil {
		t.Fatal(err)
	}
	c := argo(t, l, l.OnMain)
	for _, object := range objects {
		kind := object["kind"].(string)
		c[wanted{kind: kind, group: strings.Split(object["apiVersion"].(string), ".")[0]}.path(l.Order)] = object
	}
	return c
}

// argo is a cluster in which Argo CD has applied main, with or without the Application of the Capacity.
func argo(t *testing.T, l runplane.Look, application bool) cluster {
	t.Helper()
	const applications = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/"
	content, err := aws{}.Render(l.Order)
	var file map[string]any
	if err != nil || json.Unmarshal(content, &file) != nil {
		t.Fatalf("%s, %v", content, err)
	}
	of := []any{}
	c := cluster{}
	if application {
		of = append(of, map[string]any{"kind": "Application", "namespace": "argocd", "name": l.ResourceName(), "status": "Synced"})
		file["status"] = map[string]any{
			"sync": map[string]any{"status": "Synced", "comparedTo": map[string]any{"source": at(file, "spec", "source")}}, "health": map[string]any{"status": "Healthy"},
		}
		c[applications+l.ResourceName()] = file
	}
	c[applications+"a2p-placement-aws-eu"] = map[string]any{"status": map[string]any{
		"sync": map[string]any{"revision": l.Accepted}, "resources": of,
		"operationState": map[string]any{"phase": "Succeeded", "startedAt": "2026-12-29T04:53:00Z", "finishedAt": "2026-12-29T04:54:00Z", "syncResult": map[string]any{"revision": l.Accepted}},
	}}
	if l.Kind.Name == "access" {
		c["/api/v1/namespaces/a2p-ns-team-a"] = map[string]any{"metadata": map[string]any{"annotations": map[string]any{capacity.OwnerAnnotation: "alice"}}}
	}
	return c
}

// judged is what a2p says of a Capacity in a cluster.
func judged(t *testing.T, l runplane.Look, c cluster) (runplane.Evidence, capacity.Status) {
	t.Helper()
	e, err := NewAWS(&runplanetest.GitLab{}, c).Observe(t.Context(), l)
	if err != nil {
		t.Fatal(err)
	}
	action := capacity.Create
	if !l.OnMain {
		action = capacity.Release
	}
	s, _ := capacity.Decide(capacity.Facts{OnMain: l.OnMain, Action: action, State: capacity.Merged, Execution: e.Execution, ExecutionMessage: e.Message, Resources: e.Resources})
	return e, s
}

// says has all that a2p says for a status.
func says(e runplane.Evidence, s capacity.Status) string {
	all := e.Message
	for _, c := range s.Conditions {
		all += "\n" + c.Message
	}
	for _, r := range e.Resources {
		all += "\n" + r.Kind + ": " + r.Message
	}
	return all
}

// read has the error of moto away, which gave the same resource another account from one look to the next.
func read(c cluster) {
	condition(c.of("BucketLifecycleConfiguration"), "Synced", "True", map[string]any{"message": "", "reason": "ReconcileSuccess"})
}

// The table of the design, on main.
func TestEvidenceOnAWS(t *testing.T) {
	bucket := func(change func(map[string]any)) func(cluster) {
		return func(c cluster) { read(c); change(c.of("Bucket")) }
	}
	for name, tt := range map[string]struct {
		file   string
		change func(cluster)
		want   string
		says   string
	}{
		"works":                    {"working-storage", read, "ready observed", "Every resource"},
		"one has an error":         {"working-storage", func(cluster) {}, "degraded provider_error", "BucketLifecycleConfiguration: Crossplane: the owner has its message."},
		"begins":                   {"new-storage", func(cluster) {}, "reconciling awaiting_provider", "It waits for the Bucket."},
		"AWS refuses all":          {"refused-storage", func(cluster) {}, "degraded provider_error", "Bucket: Crossplane: create failed"},
		"no resource yet":          {"", func(cluster) {}, "drifted differs_from_main", ""},
		"paused":                   {"working-storage", bucket(func(b map[string]any) { at(b, "metadata", "annotations")["crossplane.io/paused"] = "true" }), "degraded provider_error", "paused by the platform"},
		"an error of a former one": {"working-storage", bucket(func(b map[string]any) { condition(b, "Synced", "False", map[string]any{"observedGeneration": 1}) }), "reconciling awaiting_provider", "has not reported the Bucket"},
		"not ready":                {"working-storage", bucket(func(b map[string]any) { condition(b, "Ready", "False", nil) }), "reconciling awaiting_provider", "has not reported the Bucket"},
		"not read since":           {"working-storage", bucket(func(b map[string]any) { at(b, "status", "atProvider", "tags")["a2p:owner"] = "bob" }), "reconciling awaiting_provider", "has not read the Bucket"},
		"of another owner":         {"working-storage", bucket(func(b map[string]any) { at(b, "spec", "forProvider", "tags")["a2p:owner"] = "bob" }), "drifted differs_from_main", ""},
		"another bucket":           {"working-storage", bucket(func(b map[string]any) { at(b, "metadata", "annotations")["crossplane.io/external-name"] = "mine" }), "drifted differs_from_main", ""},
		"is deleted":               {"working-storage", bucket(func(b map[string]any) { at(b, "metadata")["deletionTimestamp"] = "2026-12-29T05:00:00Z" }), "drifted differs_from_main", ""},
		"public access in its object": {"working-storage", func(c cluster) {
			read(c)
			at(c.of("BucketPublicAccessBlock"), "spec", "forProvider")["blockPublicPolicy"] = false
		}, "drifted differs_from_main", ""},
		"public access, as AWS says": {"working-storage", func(c cluster) {
			read(c)
			at(c.of("BucketPublicAccessBlock"), "status", "atProvider")["blockPublicPolicy"] = false
		}, "reconciling awaiting_provider", "has not read the BucketPublicAccessBlock"},
		"versions are kept another time": {"working-storage", func(c cluster) {
			read(c)
			rule := at(c.of("BucketLifecycleConfiguration"), "status", "atProvider")["rule"].([]any)[0]
			at(rule)["noncurrentVersionExpiration"] = []any{map[string]any{"noncurrentDays": 1}}
		}, "reconciling awaiting_provider", "has not read the BucketLifecycleConfiguration"},
	} {
		t.Run(name, func(t *testing.T) {
			l := onAWS(storages, "shop", uidOfShop, true)
			if tt.file == "new-storage" || tt.file == "refused-storage" {
				l = onAWS(storages, "refused", uidOfRefused, true)
			}
			c := argo(t, l, true)
			if tt.file != "" {
				c = recorded(t, tt.file, l)
			}
			tt.change(c)
			e, s := judged(t, l, c)
			if got := s.Phase + " " + s.Reason; got != tt.want || !strings.Contains(says(e, s), tt.says) || len(e.Resources) != 7 {
				t.Errorf("%s, want %s:\n%s", got, tt.want, says(e, s))
			}
			if (e.Made == "") == (name == "works" || name == "one has an error" || strings.Contains(name, "public access") || strings.Contains(name, "versions")) {
				t.Errorf("made at %q", e.Made)
			}
		})
	}
	// An agent does not read where its storage is.
	l := onAWS(storages, "shop", uidOfShop, true)
	if e, s := judged(t, l, recorded(t, "working-storage", l)); strings.Contains(strings.ReplaceAll(says(e, s), "observe failed", ""), l.Placement.Account) {
		t.Errorf("the account is in\n%s", says(e, s))
	}
}

// A grant, whose role is only good in the account of its placement.
func TestEvidenceOfAnAccess(t *testing.T) {
	here := func(c cluster) {
		role := at(c.of("Role"), "status", "atProvider")
		role["arn"] = strings.Replace(role["arn"].(string), "999999999999", "123456789012", 1)
	}
	for name, tt := range map[string]struct {
		change func(cluster)
		want   string
		says   []string
	}{
		"works":              {here, "ready observed", nil},
		"in another account": {func(cluster) {}, "degraded provider_error", []string{"arn:aws:iam::999999999999:role/a2p/aws-eu/a2p-acc-web-222222222222", "arn:aws:iam::123456789012:role/"}},
		"more rights": {func(c cluster) {
			here(c)
			policy := at(c.of("RolePolicy"), "status", "atProvider")
			policy["policy"] = strings.Replace(policy["policy"].(string), `"s3:GetObject",`, `"s3:GetObject","s3:PutObject",`, 1)
		}, "reconciling awaiting_provider", []string{"has not read the RolePolicy"}},
		"for another ServiceAccount": {func(c cluster) {
			here(c)
			role := at(c.of("Role"), "spec", "forProvider")
			role["assumeRolePolicy"] = strings.Replace(role["assumeRolePolicy"].(string), "team-a:shop", "team-a:other", 1)
		}, "drifted differs_from_main", nil},
		"for tokens of anybody": {func(c cluster) {
			here(c)
			role := at(c.of("Role"), "status", "atProvider")
			role["assumeRolePolicy"] = strings.Replace(role["assumeRolePolicy"].(string), `"oidc.example.com/a2p:aud":"sts.amazonaws.com",`, "", 1)
		}, "reconciling awaiting_provider", []string{"has not read the Role"}},
		"the namespace is another agent's": {func(c cluster) {
			here(c)
			at(c["/api/v1/namespaces/a2p-ns-team-a"], "metadata", "annotations")[capacity.OwnerAnnotation] = "bob"
		}, "drifted differs_from_main", []string{"must be released"}},
	} {
		l := onAWS("access", "web", uidOfWeb, true)
		c := recorded(t, "working-access", l)
		tt.change(c)
		e, s := judged(t, l, c)
		if got := s.Phase + " " + s.Reason; got != tt.want || len(e.Resources) != 4 {
			t.Errorf("%s: %s, want %s:\n%s", name, got, tt.want, says(e, s))
		}
		for _, text := range tt.says {
			if !strings.Contains(says(e, s), text) {
				t.Errorf("%s: no %q in\n%s", name, text, says(e, s))
			}
		}
	}
}

// Nothing says that a Capacity has ended but the proof of the cluster that had it.
func TestReleaseOnAWS(t *testing.T) {
	const records = "/api/v1/namespaces/a2p-jobs-aws-eu/configmaps/a2p-"
	record := func(data map[string]any) func(cluster) {
		return func(c cluster) {
			c[records+uidOfShop] = map[string]any{"data": data}
			c[records+uidOfWeb] = map[string]any{"data": data}
		}
	}
	of := func(kind, name, state string) map[string]any {
		return map[string]any{"kind": kind, "name": name, "owner": "alice", "state": state}
	}
	wrong := of("access", "web", "made")
	wrong["refused"] = "the placement aws-eu has the role arn:aws:iam::999999999999:role/a2p-crossplane, and the file says the account 123456789012"
	storage, access := onAWS(storages, "shop", uidOfShop, false), onAWS("access", "web", uidOfWeb, false)
	for name, tt := range map[string]struct {
		look   runplane.Look
		file   string
		change func(cluster)
		want   string
		says   []string
	}{
		"ended":                   {storage, "", record(of(storages, "shop", "ended")), "released resources_gone", nil},
		"ended, an access":        {access, "", record(of("access", "web", "ended")), "released resources_gone", nil},
		"a new cluster":           {storage, "", func(cluster) {}, "failed release_failed", []string{"never had it whole"}},
		"made, and not ended":     {storage, "", record(of(storages, "shop", "made")), "failed release_failed", []string{"no proof that AWS removed it"}},
		"the end of another":      {storage, "", record(of(storages, "other", "ended")), "failed release_failed", nil},
		"the end of another kind": {storage, "", record(of("access", "shop", "ended")), "failed release_failed", nil},
		"role of another account": {access, "", record(wrong), "failed release_failed", []string{"arn:aws:iam::999999999999", "123456789012"}},
		"full":                    {storage, "full-storage", record(of(storages, "shop", "made")), "failed release_failed", []string{"BucketNotEmpty"}},
		"it goes on":              {access, "working-access", record(of("access", "web", "made")), "releasing awaiting_provider", nil},
		"the Application is still there": {storage, "", func(c cluster) {
			maps.Copy(c, argo(t, onAWS(storages, "shop", uidOfShop, true), true))
			at(c["/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-placement-aws-eu"], "status")["resources"] = []any{}
		}, "releasing awaiting_provider", nil},
	} {
		c := argo(t, tt.look, false)
		if tt.file != "" {
			c = recorded(t, tt.file, tt.look)
		}
		tt.change(c)
		e, s := judged(t, tt.look, c)
		if got := s.Phase + " " + s.Reason; got != tt.want {
			t.Errorf("%s: %s, want %s:\n%s", name, got, tt.want, says(e, s))
		}
		for _, text := range tt.says {
			if !strings.Contains(says(e, s), text) {
				t.Errorf("%s: no %q in\n%s", name, text, says(e, s))
			}
		}
	}
	// Before anything was merged, and when a file from before a2p's records was here, nothing can be in the way of another.
	for _, change := range []func(*runplane.Look){func(l *runplane.Look) { l.Accepted = "" }, func(l *runplane.Look) { l.UID = "" }} {
		l := storage
		change(&l)
		if e, err := NewAWS(nil, nil).Observe(t.Context(), l); err != nil || len(e.Resources) != 0 || e.Resources == nil || e.Execution != "" {
			t.Errorf("%+v, %v", e, err)
		}
	}
}

func TestOfferingOnAWS(t *testing.T) {
	where := capacity.Placement{Name: "aws-eu", Provider: "aws", Account: "123456789012", Region: "eu-west-1", Modules: map[string]json.RawMessage{"crossplane-aws": json.RawMessage(place)}}
	bare, branch := where, where
	bare.Modules = nil
	where.Modules = map[string]json.RawMessage{"crossplane-aws": json.RawMessage(strings.Replace(place, `"main"`, `"`+strings.Repeat("a", 40)+`"`, 1))}
	for name, tt := range map[string]struct {
		kind     string
		settings capacity.Parameters
		at       capacity.Placement
		want     string
	}{
		"storage":            {storages, capacity.Parameters{expiry: 365}, where, ""},
		"access":             {"access", nil, where, ""},
		"no days":            {storages, nil, where, "from 1 to 365"},
		"more than a year":   {storages, capacity.Parameters{expiry: 366}, where, "from 1 to 365"},
		"days of an access":  {"access", capacity.Parameters{expiry: 30}, where, "no setting expire_noncurrent_days for the kind access"},
		"a role to be taken": {storages, capacity.Parameters{expiry: 30, "role_arn": "arn"}, where, "no setting role_arn"},
		"nothing of a place": {"access", nil, bare, "the member crossplane-aws of the placement aws-eu"},
		"a branch":           {"access", nil, branch, "revision must be a commit"},
	} {
		faults := ""
		for _, err := range NewAWS(nil, nil).CheckOffering(capacity.Offering{Kind: tt.kind, Settings: tt.settings}, []capacity.Placement{tt.at}) {
			faults += err.Error() + "\n"
		}
		if (tt.want == "") != (faults == "") || !strings.Contains(faults, tt.want) {
			t.Errorf("%s: %q, want %q", name, faults, tt.want)
		}
	}
}
