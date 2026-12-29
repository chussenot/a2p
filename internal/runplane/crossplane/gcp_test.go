package crossplane

import (
	"encoding/json"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

const (
	projectOnGCP = `{"project":"a2p-gcp-eu","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"main",` +
		`"audience":"//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster","number":"210987654321"}`
	projectOfGKE = `{"project":"a2p-gcp-eu","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"main","audience":"a2p-dev.svc.id.goog","number":"210987654321"}`
)

var settingsOnGCP = map[string]capacity.Settings{
	storages: {Placement: json.RawMessage(projectOnGCP), Offering: capacity.Parameters{expiry: 30, recovery: 7}},
	"access": {Placement: json.RawMessage(projectOnGCP), Service: uidOfShop},
}

func TestConformanceOnGCP(t *testing.T) {
	build := func(g *runplanetest.GitLab) runplane.Module { return NewGCP(g) }
	runplanetest.Run(t, build, settingsOnGCP)
	ofGKE := maps.Clone(settingsOnGCP)
	for kind, s := range ofGKE {
		s.Placement = json.RawMessage(projectOfGKE)
		ofGKE[kind] = s
	}
	runplanetest.Run(t, build, ofGKE)
}

// onGCP is a question about one of the Capacities of testdata/working-{bucket,grant}.json.
func onGCP(kind, name, uid string, onMain bool) runplane.Look {
	l := onAWS(kind, name, uid, onMain)
	settings := settingsOnGCP[kind]
	l.Settings = &settings
	l.Placement = capacity.Placement{Name: "gcp-eu", Provider: "gcp", Account: "a2p-dev", Region: "europe-west1"}
	return l
}

// The admission policy (platform/a2p/applications.yaml) lets a value of a file be one word.
func TestFileOnGCP(t *testing.T) {
	for placement, want := range map[string]string{projectOnGCP: `"audience": "210987654321.a2p-workloads.cluster"`, projectOfGKE: `"audience": "a2p-dev.svc.id.goog"`} {
		l := onGCP("access", "web", uidOfWeb, true)
		l.Settings.Placement = json.RawMessage(placement)
		if content, err := NewGCP(nil).Render(l.Order); err != nil || !strings.Contains(string(content), want) || !strings.Contains(string(content), `"number": "210987654321"`) {
			t.Errorf("no %s in\n%s, %v", want, content, err)
		}
	}
}

// The table of the design, and what only Google Cloud has of it.
func TestEvidenceOnGCP(t *testing.T) {
	read := func(b map[string]any) map[string]any { return at(b, "status", "atProvider") }
	for name, tt := range map[string]struct {
		change func(map[string]any)
		want   string
		says   string
	}{
		"works":               {func(map[string]any) {}, "ready observed", "Every resource"},
		"of another project":  {func(b map[string]any) { read(b)["projectNumber"] = 999999999999 }, "degraded provider_error", "the owner has its message"},
		"of no known project": {func(b map[string]any) { delete(read(b), "projectNumber") }, "degraded provider_error", "the owner has its message"},
		"of another project, while it is not ready": {func(b map[string]any) {
			read(b)["projectNumber"] = 999999999999
			condition(b, "Ready", "False", nil)
		}, "degraded provider_error", ""},
		"of something else in the project": {func(b map[string]any) { at(read(b), "labels")["a2p-uid"] = uidOfWeb }, "degraded provider_error", "the labels of something else"},
		"of another owner":                 {func(b map[string]any) { at(read(b), "labels")["a2p-owner"] = "bob" }, "degraded provider_error", "the labels of something else"},
		"Google refuses it": {func(b map[string]any) {
			condition(b, "Synced", "False", map[string]any{"message": "create failed: Error 403"})
			b["status"].(map[string]any)["atProvider"] = map[string]any{}
		}, "degraded provider_error", "create failed: Error 403"},
		"nothing was read yet":                    {func(b map[string]any) { delete(at(b, "status"), "atProvider") }, "reconciling awaiting_provider", "has not read the Bucket in Google Cloud"},
		"public":                                  {func(b map[string]any) { read(b)["publicAccessPrevention"] = "inherited" }, "reconciling awaiting_provider", "has not read"},
		"with rights on single objects":           {func(b map[string]any) { read(b)["uniformBucketLevelAccess"] = false }, "reconciling awaiting_provider", "has not read"},
		"without versions":                        {func(b map[string]any) { at(read(b), "versioning")["enabled"] = false }, "reconciling awaiting_provider", "has not read"},
		"in the United States":                    {func(b map[string]any) { read(b)["location"] = "US" }, "reconciling awaiting_provider", "has not read"},
		"what was deleted stays for another time": {func(b map[string]any) { at(read(b), "softDeletePolicy")["retentionDurationSeconds"] = 0 }, "reconciling awaiting_provider", "has not read"},
		"objects end after a day": {func(b map[string]any) {
			rules := read(b)["lifecycleRule"].([]any)
			read(b)["lifecycleRule"] = append(rules, map[string]any{"action": map[string]any{"type": "Delete"}, "condition": map[string]any{"age": 1, "withState": "ANY"}})
		}, "reconciling awaiting_provider", "has not read"},
		"in its object, of another project": {func(b map[string]any) { at(b, "spec", "forProvider")["project"] = "other" }, "drifted differs_from_main", ""},
		"another bucket":                    {func(b map[string]any) { at(b, "metadata", "annotations")["crossplane.io/external-name"] = "mine" }, "drifted differs_from_main", ""},
	} {
		l := onGCP(storages, "shop", uidOfShop, true)
		c := recorded(t, "working-bucket", l)
		tt.change(c.of("Bucket"))
		e, s := judged(t, l, c)
		if got := s.Phase + " " + s.Reason; got != tt.want || !strings.Contains(says(e, s), tt.says) || len(e.Resources) != 2 {
			t.Errorf("%s: %s, want %s:\n%s", name, got, tt.want, says(e, s))
		}
		if (e.Made != "") != (name == "works") {
			t.Errorf("%s: made at %q", name, e.Made)
		}
		// Nor does an agent read where its storage is.
		for _, secret := range []string{"gcp-eu", "a2p-dev", "210987654321", "999999999999"} {
			if strings.Contains(says(e, s), secret) {
				t.Errorf("%s: %s is in\n%s", name, secret, says(e, s))
			}
		}
	}
	// Whoever runs a2p reads it.
	l := onGCP(storages, "shop", uidOfShop, true)
	log := &strings.Builder{}
	l.Log = slog.New(slog.NewTextHandler(log, nil))
	c := recorded(t, "working-bucket", l)
	read(c.of("Bucket"))["projectNumber"] = 999999999999
	if judged(t, l, c); !strings.Contains(log.String(), "999999999999") || !strings.Contains(log.String(), "210987654321") {
		t.Errorf("the log has no word of the other project: %s", log)
	}
}

func TestEvidenceOfAnAccessOnGCP(t *testing.T) {
	const objects = "/apis/storage.gcp.m.upbound.io/v1beta1/namespaces/a2p-place-gcp-eu/bucketiammembers/a2p-acc-web-"
	ofGKE := func(g map[string]any, number, account string) {
		for _, member := range []string{"spec", "status"} {
			in := at(g, member, map[string]string{"spec": "forProvider", "status": "atProvider"}[member])
			in["member"] = "principal://iam.googleapis.com/projects/" + number + "/locations/global/workloadIdentityPools/a2p-dev.svc.id.goog/subject/ns/a2p-ns-team-a/sa/" + account
		}
	}
	for name, tt := range map[string]struct {
		placement string
		change    func(cluster, map[string]any)
		want      string
		resources int
		says      string
	}{
		"works":               {projectOnGCP, func(cluster, map[string]any) {}, "ready observed", 3, ""},
		"works on GKE":        {projectOfGKE, func(_ cluster, g map[string]any) { ofGKE(g, "210987654321", "shop") }, "ready observed", 3, ""},
		"GKE of others":       {projectOfGKE, func(_ cluster, g map[string]any) { ofGKE(g, "999999999999", "shop") }, "drifted differs_from_main", 3, ""},
		"another pod of GKE":  {projectOfGKE, func(_ cluster, g map[string]any) { ofGKE(g, "210987654321", "other") }, "drifted differs_from_main", 3, ""},
		"to a pool of nobody": {projectOfGKE, func(cluster, map[string]any) {}, "drifted differs_from_main", 3, ""},
		"to another ServiceAccount": {projectOnGCP, func(_ cluster, g map[string]any) {
			in := at(g, "spec", "forProvider")
			in["member"] = strings.Replace(in["member"].(string), ":shop", ":other", 1)
		}, "drifted differs_from_main", 3, ""},
		"to the pods of another project": {projectOnGCP, func(_ cluster, g map[string]any) {
			in := at(g, "spec", "forProvider")
			in["member"] = strings.Replace(in["member"].(string), "210987654321", "999999999999", 1)
		}, "drifted differs_from_main", 3, ""},
		"more rights, as Google says": {projectOnGCP, func(_ cluster, g map[string]any) {
			at(g, "status", "atProvider")["role"] = "roles/storage.admin"
		}, "reconciling awaiting_provider", 3, ""},
		"to another bucket, as Google says": {projectOnGCP, func(_ cluster, g map[string]any) {
			at(g, "status", "atProvider")["bucket"] = "b/a2p-os-shop-222222222222"
		}, "reconciling awaiting_provider", 3, ""},
		"the grant to write is still there": {projectOnGCP, func(c cluster, g map[string]any) {
			former := maps.Clone(g)
			c[objects+"read-write"] = former
		}, "drifted differs_from_main", 4, ""},
		"the grant to write is about to go": {projectOnGCP, func(c cluster, g map[string]any) {
			c[objects+"read-write"] = maps.Clone(g)
			installing("Running")(c)
		}, "provisioning executing", 4, "Argo CD is installing the access"},
		"the grant to write stays, as Google refuses": {projectOnGCP, func(c cluster, g map[string]any) {
			content, _ := json.Marshal(g)
			var former map[string]any
			_ = json.Unmarshal(content, &former)
			at(former, "metadata")["deletionTimestamp"] = "2026-12-29T05:00:00Z"
			condition(former, "Synced", "False", map[string]any{"message": "delete failed: Error 403"})
			c[objects+"read-write"] = former
			installing("Running")(c)
		}, "drifted differs_from_main", 4, ""},
		"no grant while the bucket was not read": {projectOnGCP, func(c cluster, _ map[string]any) {
			delete(c, objects+"read-only")
			installing("Running")(c)
		}, "provisioning executing", 3, "Argo CD is installing the access"},
		"no grant any more": {projectOnGCP, func(c cluster, _ map[string]any) {
			delete(c, objects+"read-only")
			installing("Succeeded")(c)
		}, "drifted differs_from_main", 3, ""},
		// The bucket of the storage went, and somebody else made one of its name.
		"on the bucket of a stranger": {projectOnGCP, func(c cluster, _ map[string]any) {
			at(c.of("Bucket"), "status", "atProvider")["projectNumber"] = 999999999999
		}, "degraded provider_error", 3, "the owner has its message"},
		"on the bucket of another storage": {projectOnGCP, func(c cluster, _ map[string]any) {
			at(c.of("Bucket"), "status", "atProvider", "labels")["a2p-uid"] = uidOfWeb
		}, "degraded provider_error", 3, "has the Bucket of its service with the labels of something else"},
		"without the object of the bucket": {projectOnGCP, func(c cluster, _ map[string]any) {
			maps.DeleteFunc(c, func(_ string, object map[string]any) bool { return object["kind"] == "Bucket" })
		}, "reconciling awaiting_provider", 3, "The Bucket of its service is not there"},
	} {
		l := onGCP("access", "web", uidOfWeb, true)
		l.Settings.Placement = json.RawMessage(tt.placement)
		c := recorded(t, "working-grant", l)
		maps.Copy(c, recorded(t, "working-bucket", onGCP(storages, "shop", uidOfShop, true)))
		grant := c[objects+"read-only"]
		if grant == nil {
			t.Fatalf("no grant in %v", c)
		}
		tt.change(c, grant)
		e, s := judged(t, l, c)
		if got := s.Phase + " " + s.Reason; got != tt.want || len(e.Resources) != tt.resources || e.Made != "" || !strings.Contains(says(e, s), tt.says) {
			t.Errorf("%s: %s, want %s, made at %q:\n%s", name, got, tt.want, e.Made, says(e, s))
		}
	}
}

func TestReleaseOnGCP(t *testing.T) {
	record := func(kind, name, state string) func(cluster) {
		return func(c cluster) {
			for _, uid := range []string{uidOfShop, uidOfWeb} {
				c["/api/v1/namespaces/a2p-jobs-gcp-eu/configmaps/a2p-"+uid] = map[string]any{"data": map[string]any{"kind": kind, "name": name, "owner": "alice", "state": state}}
			}
		}
	}
	storage, access := onGCP(storages, "shop", uidOfShop, false), onGCP("access", "web", uidOfWeb, false)
	for name, tt := range map[string]struct {
		look   runplane.Look
		file   string
		change func(cluster)
		want   string
		says   string
	}{
		"ended":            {storage, "", record(storages, "shop", "ended"), "released resources_gone", ""},
		"ended, an access": {access, "", record("access", "web", "ended"), "released resources_gone", ""},
		"a new cluster":    {storage, "", func(cluster) {}, "failed release_failed", "nothing says that Google Cloud removed it"},
		"full": {storage, "working-bucket", func(c cluster) {
			at(c.of("Bucket"), "metadata")["deletionTimestamp"] = "2026-12-29T07:00:00Z"
			condition(c.of("Bucket"), "Synced", "False", map[string]any{"message": "delete failed: async delete failed: failed to delete the resource: " +
				"[{0 could not delete non-empty bucket due to error when listing contents: googleapi: Error 403: a2p-crossplane@a2p-dev.iam.gserviceaccount.com " +
				"does not have storage.objects.list access to the Google Cloud Storage bucket., forbidden  []}]"})
		}, "failed release_failed", "Crossplane: could not delete non-empty bucket. The owner has its message."},
		"the grant of the former role is still there": {access, "working-grant", func(c cluster) {
			record("access", "web", "ended")(c)
			const objects = "/apis/storage.gcp.m.upbound.io/v1beta1/namespaces/a2p-place-gcp-eu/bucketiammembers/a2p-acc-web-"
			c[objects+"read-write"] = c[objects+"read-only"]
			delete(c, objects+"read-only")
		}, "releasing awaiting_provider", ""},
	} {
		c := argo(t, tt.look, false)
		if tt.file != "" {
			c = recorded(t, tt.file, tt.look)
		}
		tt.change(c)
		e, s := judged(t, tt.look, c)
		if got := s.Phase + " " + s.Reason; got != tt.want || !strings.Contains(says(e, s), tt.says) {
			t.Errorf("%s: %s, want %s:\n%s", name, got, tt.want, says(e, s))
		}
	}
}

func TestOfferingOnGCP(t *testing.T) {
	good := strings.Replace(projectOnGCP, `"main"`, `"`+strings.Repeat("a", 40)+`"`, 1)
	days := capacity.Parameters{expiry: 30, recovery: 7}
	for name, tt := range map[string]struct {
		kind     string
		settings capacity.Parameters
		member   string
		want     []string // each once, and nothing else
	}{
		"storage":              {storages, days, good, nil},
		"access":               {"access", nil, good, nil},
		"no days":              {storages, nil, good, []string{"expire_noncurrent_days must be a number of days from 1 to 365", "soft_delete_days must be a number of days from 7 to 90"}},
		"no soft delete":       {storages, capacity.Parameters{expiry: 30, recovery: 0}, good, []string{"soft_delete_days must be"}},
		"days of an access":    {"access", days, good, []string{"no setting expire_noncurrent_days", "no setting soft_delete_days"}},
		"nothing of a place":   {"access", nil, "", []string{"the member crossplane-gcp of the placement gcp-eu: there is none"}},
		"a branch":             {"access", nil, projectOnGCP, []string{"revision must be a commit"}},
		"no number":            {"access", nil, strings.Replace(good, `"number":"210987654321"`, `"number":"a2p-dev"`, 1), []string{"the member crossplane-gcp of the placement gcp-eu: number must be"}},
		"a pool of nobody":     {"access", nil, strings.Replace(good, "//iam", "https://iam", 1), []string{"audience names no pool"}},
		"a member too many":    {"access", nil, strings.Replace(good, `"number"`, `"role":"x","number"`, 1), []string{`unknown field "role"`}},
		"a number, not a text": {"access", nil, strings.Replace(good, `"210987654321"`, `210987654321`, 1), []string{"cannot unmarshal number"}},
	} {
		where := capacity.Placement{Name: "gcp-eu", Provider: "gcp", Account: "a2p-dev", Region: "europe-west1"}
		if tt.member != "" {
			where.Modules = map[string]json.RawMessage{nameOfGCP: json.RawMessage(tt.member)}
		}
		faults := NewGCP(nil).CheckOffering(capacity.Offering{Kind: tt.kind, Settings: tt.settings}, []capacity.Placement{where})
		if len(faults) != len(tt.want) {
			t.Errorf("%s: %v, want %q", name, faults, tt.want)
			continue
		}
		for i, want := range tt.want {
			if !strings.Contains(faults[i].Error(), want) {
				t.Errorf("%s: %q, want %q", name, faults[i], want)
			}
		}
	}
}
