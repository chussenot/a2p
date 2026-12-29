package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane/terraform"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

const (
	awsEU     = `{"name":"aws-eu","provider":"aws","account":"123456789012","region":"eu-west-1","residency":"eu","environment":"development"}`
	storageEU = `{"kind":"object-storage","plan":"standard","module":"terraform-aws","placements":["aws-eu"],"description":"Former versions stay for 30 days","settings":{"root_module":1,"expire_noncurrent_days":30}}`
	accessEU  = `{"kind":"access","module":"terraform-aws","placements":["aws-eu"],"settings":{"root_module":1}}`

	mayStore      = `{"max_open_changes":9,"placements":["local","aws-eu"],"kinds":{"object-storage":{"values":{"plan":["standard"]}},"access":{},"attachment":{},"redis":{},"namespace":{}}}`
	createStorage = `{"kind":"object-storage","name":"stems","parameters":{"plan":"standard"}}`
	storageStems  = capacities + "/object-storage.stems"
	accessX       = capacities + "/access.x"
)

// grant is the body of the creation of an access.
func grant(name, service, namespace, account, role string) string {
	return fmt.Sprintf(`{"kind":"access","name":%q,"parameters":{"service":%q,"namespace":%q,"service_account":%q,"role":%q}}`, name, service, namespace, account, role)
}

// newCloudWorld is a world where alice and bob can have storage in a cloud, alice has a namespace and a redis, and
// bob a namespace. No cloud is behind it: what the jobs say of one is written by the tests.
func newCloudWorld(t *testing.T) *world {
	t.Helper()
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.offers(awsEU, storageEU+","+accessEU)
	w.policy("alice", mayStore)
	w.policy("bob", mayStore)
	size := capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}
	w.owns("alice", "namespace", "team-a", size)
	w.owns("bob", "namespace", "team-b", size)
	w.owns("alice", "redis", "orders", capacity.Parameters{"plan": "small"})
	return w
}

// stored makes the storage of alice, on main.
func (w *world) stored() {
	w.t.Helper()
	w.want(w.send("alice", http.MethodPost, capacities, createStorage, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
}

// Nobody offers a storage without a configuration: it is not listed, and refused like a kind outside the policy.
func TestStorageThatNobodyOffers(t *testing.T) {
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"object-storage":{"values":{"plan":["standard"]}},"access":{},"namespace":{}}}`)
	if kinds, _ := w.finds("alice"); !reflect.DeepEqual(kinds, []string{"namespace"}) {
		t.Errorf("the kinds are %v", kinds)
	}
	w.want(w.send("alice", http.MethodPost, capacities, createStorage, 1), 403, "forbidden")
	w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-a", "encoder", "read-only"), 2), 403, "forbidden")
	w.wantWrites(0)
}

func TestStorage(t *testing.T) {
	w := newCloudWorld(t)
	kinds, _ := w.finds("alice")
	if got := strings.Join(kinds, " "); got != "namespace redis attachment object-storage access" {
		t.Errorf("the kinds are %s", got)
	}
	for _, body := range []string{`{"plan":"standard","region":"eu-west-1"}`, `{"plan":"standard","encryption":"none"}`, `{"plan":"other"}`} {
		w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"object-storage","name":"x","parameters":`+body+`}`, 7), 200, "invalid_parameters")
	}
	w.wantWrites(0)
	w.stored()
	uid := w.query("SELECT uid FROM capacity WHERE name = 'stems'")
	if file := w.gitlab.files["capacity/terraform-aws/aws-eu/object-storage/stems.json"]; !strings.Contains(file, `"uid": "`+uid+`"`) || !strings.Contains(file, `"plan": "standard"`) {
		t.Errorf("the file is %q", file)
	}
	a := w.get("alice", storageStems)
	w.want(a, 200, "")
	want := map[string]any{"interface": "s3", "attributes": map[string]any{"bucket": "a2p-os-stems-" + uid[4:16], "region": "eu-west-1"}}
	if !reflect.DeepEqual(a.body["capacity"].(map[string]any)["connection"], want) {
		t.Errorf("the connection is that of %s", a.raw)
	}
	// Without the placement in its policy, there is nothing for it to request.
	w.policy("alice", strings.Replace(mayStore, `,"aws-eu"`, "", 1))
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createStorage, "stems", "more", 1), 2), 403, "forbidden")
}

// The life of a storage, by what the jobs say of it and when they said it: a2p sees nothing of the cloud itself.
func TestStorageByItsEvidence(t *testing.T) {
	w := newCloudWorld(t)
	w.gitlab.edit(func() { w.gitlab.apply = "" }) // no job runs unless the test says so
	w.stored()
	uid := w.query("SELECT uid FROM capacity WHERE name = 'stems'")
	// says is the document of a job, which found the bucket and its block of public access in these states.
	says := func(job, outcome string, bucket, block capacity.ResourceState, ago time.Duration) {
		d := terraform.Document{
			Schema: 1, UID: uid, Capacity: "object-storage.stems", Module: "terraform-aws", Placement: "aws-eu", Action: job, Outcome: outcome,
			BeganAt: time.Now().Add(-ago - time.Minute), EndedAt: time.Now().Add(-ago), Resources: []terraform.DocumentResource{},
		}
		status := "success"
		if outcome == "failed" {
			status, d.Message = "failed", "deleting S3 Bucket: BucketNotEmpty: The bucket you tried to delete is not empty"
		}
		if d.Ended = bucket == capacity.Absent; !d.Ended {
			d.Resources = append(d.Resources, terraform.DocumentResource{Type: "aws_s3_bucket", Name: "this", State: bucket, Health: "working"},
				terraform.DocumentResource{Type: "aws_s3_bucket_public_access_block", Name: "this", State: block, Health: "working"})
		}
		w.gitlab.edit(func() {
			if job != "apply" { // the merge has made the pipeline of that one
				w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: len(w.gitlab.pipelines) + 1, commit: w.gitlab.head, source: "schedule"})
			}
			p := &w.gitlab.pipelines[len(w.gitlab.pipelines)-1]
			d.Revision = sha(p.commit)
			document, _ := json.Marshal(d)
			p.job, p.name, p.uid, p.document = status, job+" aws-eu", uid, string(document)
		})
	}
	phase := func(want string) reply {
		t.Helper()
		w.observe()
		a := w.get("alice", storageStems)
		if a.phase() != want {
			t.Fatalf("phase %q, want %q: %s", a.phase(), want, a.raw)
		}
		return a
	}
	phase("provisioning awaiting_execution")
	says("apply", "succeeded", capacity.Matching, capacity.Matching, 30*time.Hour)
	phase("unknown evidence_stale") // the schedule has stopped
	if age := w.numbers()[`a2p_evidence_age_seconds{module="terraform-aws",placement="aws-eu"}`]; !about(age, 30*3600) {
		t.Errorf("the metric says that the evidence is %v s old", age)
	}
	says("refresh", "succeeded", capacity.Matching, capacity.Matching, 2*time.Hour)
	phase("ready observed")
	says("refresh", "succeeded", capacity.Matching, capacity.Different, time.Hour)
	phase("drifted differs_from_main")

	w.want(w.send("alice", http.MethodPost, storageStems+"/release", "", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	phase("releasing awaiting_execution")
	says("apply", "failed", capacity.Different, capacity.Different, 40*time.Minute)
	if a := phase("failed release_failed"); !strings.Contains(a.raw, "is not empty") {
		t.Errorf("its owner does not read why: %s", a.raw)
	}
	w.want(w.send("bob", http.MethodPost, capacities, createStorage, 1), 200, "name_unavailable")
	says("finish", "succeeded", capacity.Absent, capacity.Absent, 48*time.Hour) // the end does not get old
	phase("released resources_gone")
	w.want(w.send("bob", http.MethodPost, capacities, createStorage, 2), 202, "")
	if other := w.query("SELECT uid FROM capacity WHERE name = 'stems' AND ended_at IS NULL"); other == uid {
		t.Error("the storage of bob has the names of the one of alice")
	}
}

func TestAccess(t *testing.T) {
	w := newCloudWorld(t)
	w.stored()
	mine := grant("x", "object-storage.stems", "team-a", "encoder", "read-write")

	before := w.requests()
	w.refusedAt(w.send("bob", http.MethodPost, capacities, strings.Replace(mine, "team-a", "team-b", 1), 2), "service", notYourService)
	w.refusedAt(w.send("alice", http.MethodPost, capacities, strings.Replace(mine, "team-a", "team-b", 1), 3), "namespace", notYourNamespace)
	w.refusedAt(w.send("alice", http.MethodPost, capacities, strings.Replace(mine, "stems", "nothing", 1), 4), "service", notYourService)
	w.refusedAt(w.send("alice", http.MethodPost, capacities, strings.Replace(mine, "object-storage.stems", "redis.orders", 1), 5), "service",
		"service must be the id of a Capacity of a kind that connects by access, as object-storage.orders")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("y", "object-storage.stems", "team-a", "s"), 6), "service",
		"service must be the id of a Capacity of a kind that can be attached, as redis.orders")
	if w.requests() != before {
		t.Error("a refusal was recorded")
	}

	// Where its service is, though the policy lost the placement.
	w.policy("alice", strings.Replace(mayStore, `,"aws-eu"`, "", 1))
	w.want(w.send("alice", http.MethodPost, capacities, mine, 7), 202, "")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, grant("y", "object-storage.stems", "team-a", "encoder", "read-only"), 8), "service_account",
		"service_account must not have this service by another access of yours, whose role you can change: access.x")
	w.want(w.send("alice", http.MethodPost, capacities, grant("y", "object-storage.stems", "team-a", "other", "read-only"), 9), 202, "")
	w.gitlab.merge(2)
	w.follow()
	service := w.query("SELECT uid FROM capacity WHERE name = 'stems'")
	if got := w.query("SELECT r.settings->>'service' FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE c.kind = 'access' AND c.name = 'x'"); got != service {
		t.Errorf("the access is recorded for the service %s, want %s", got, service)
	}
	if got := w.query("SELECT module || ' ' || placement FROM capacity WHERE kind = 'access' AND name = 'x'"); got != "terraform-aws aws-eu" {
		t.Errorf("the access is made by %s", got)
	}

	// Only its role changes.
	w.want(w.send("alice", http.MethodPut, accessX, `{"parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"other","role":"read-write"}}`, 10), 200, "invalid_parameters")
	w.want(w.send("alice", http.MethodPut, accessX, `{"parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"encoder","role":"read-only"}}`, 11), 202, "")
}

// What an access names is in use. An agent of a former version reads of the kinds that it has, and that there is more.
func TestAccessKeepsWhatItNames(t *testing.T) {
	w := newCloudWorld(t)
	w.stored()
	w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-a", "encoder", "read-only"), 2), 202, "")
	w.inUse(w.send("alice", http.MethodPost, storageStems+"/release", "", 3), "These Capacities name it: access.x. Release them first.")
	w.inUse(w.release("alice", 3), "These Capacities name it: access.x. Release them first.")
	w.want(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "cache"), 4), 202, "")
	w.inUse(w.release("alice", 3), "These Capacities name it: access.x, attachment.y. Release them first.")
	if _, err := store.ReleaseCapacity(t.Context(), w.admin, "namespace.team-a"); err == nil || !strings.Contains(err.Error(), "access.x, attachment.y") {
		t.Errorf("an administrator's release: %v", err)
	}

	declare(t, former...)
	w.server = w.start()
	a := w.release("alice", 3)
	w.inUse(a, "These attachments name it: attachment.y. Release them first. Others that name it: 1. A profile that declares a later version sees them.")
	if strings.Contains(a.raw, "access") {
		t.Errorf("a former version reads of an access: %s", a.raw)
	}
	declare(t, ucp.Version20261224)
	w.server = w.start()
	if a := w.release("alice", 3); a.status != 403 || a.body["content"] != namedByOthers {
		t.Errorf("in the first version: %s", a.raw)
	}
}

// A grant does not follow a namespace to another agent (capacity-access): its name is not free while a living access
// names it.
func TestNamespaceThatAnAccessNames(t *testing.T) {
	w := newCloudWorld(t)
	w.stored()
	w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-a", "encoder", "read-only"), 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	// Somebody removed the namespace by hand, and nothing of it is left.
	w.gitlab.edit(func() { delete(w.gitlab.files, withModule("namespace").Path("team-a")) })
	w.exec("UPDATE capacity SET ended_at = now() WHERE kind = 'namespace' AND name = 'team-a'")
	const again = `{"kind":"namespace","name":"team-a","parameters":{"cpu_millicores":500,"memory_mib":512,"pods":5}}`
	w.want(w.send("bob", http.MethodPost, capacities, again, 1), 200, "name_unavailable")
	// Its owner can have it again.
	w.want(w.send("alice", http.MethodPost, capacities, again, 3), 202, "")
}

// A storage in Google Cloud is another plan. Both say how they are used, and the release what Google keeps.
func TestStorageInTwoClouds(t *testing.T) {
	const pool = "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters/providers/a2p-dev"
	w := newCloudWorld(t)
	googles := `{"kind":"object-storage","plan":"standard-gcs","module":"terraform-gcp","placements":["gcp-eu"],"description":"Former versions stay for 30 days.","settings":{"root_module":1,"expire_noncurrent_days":30,"soft_delete_days":7}},` +
		`{"kind":"access","module":"terraform-gcp","placements":["gcp-eu"],"settings":{"root_module":1}}`
	w.offers(awsEU+`,{"name":"gcp-eu","provider":"gcp","account":"a2p-dev","region":"europe-west1","residency":"eu","environment":"development","terraform-gcp":{"audience":"`+pool+`"}}`,
		storageEU+","+accessEU+","+googles)
	says := func(kind string) string { return jsonText(kindOf(w.get("alice", "/v1/kinds"), kind)) }
	if got := says("object-storage"); strings.Contains(got, "gcs") || strings.Contains(got, "Its interface is") {
		t.Errorf("an agent reads of a cloud that it cannot have: %s", got)
	}
	w.policy("alice", strings.NewReplacer(`"aws-eu"`, `"aws-eu","gcp-eu"`, `["standard"]`, `["standard","standard-gcs"]`).Replace(mayStore))
	storage := says("object-storage")
	for _, part := range []string{
		"Its connection has the interface s3 and the attributes bucket and region, or the interface gcs and the attributes bucket.",
		"Former versions stay for 30 days Its interface is s3.",
		"Former versions stay for 30 days. It is Cloud Storage, which a client for S3 cannot use. Google refuses a name with google in it. Who can write can also delete former versions: " +
			"Google keeps what was deleted for 7 days, in which it can be brought back. Its interface is gcs.",
	} {
		if !strings.Contains(storage, part) {
			t.Errorf("no agent reads %q in %s", part, storage)
		}
	}
	if got := says("access"); !strings.Contains(got, "the interface aws-role and the attributes role_arn and audience, or the interface gcp-principal and the attributes audience.") {
		t.Errorf("the access says %s", got)
	}

	// What Google refuses by its names, an agent reads at once.
	a := w.send("alice", http.MethodPost, capacities, strings.NewReplacer("stems", "my-g00gle-files", "standard", "standard-gcs").Replace(createStorage), 90)
	if w.want(a, 200, "invalid_parameters"); a.message()["path"] != "$.name" {
		t.Errorf("the agent does not read what is wrong: %s", a.raw)
	}
	if n := w.query("SELECT count(*)::text FROM capacity WHERE name = 'my-g00gle-files'"); n != "0" {
		t.Error("what was refused is recorded")
	}

	w.want(w.send("alice", http.MethodPost, capacities, strings.NewReplacer("stems", "masters", "standard", "standard-gcs").Replace(createStorage), 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	uid := w.query("SELECT uid FROM capacity WHERE name = 'masters'")
	w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.masters", "team-a", "encoder", "read-write"), 2), 202, "")
	for path, want := range map[string]string{
		capacities + "/object-storage.masters": `{"attributes":{"bucket":"a2p-os-masters-` + uid[4:16] + `"},"interface":"gcs"}`,
		accessX:                                `{"attributes":{"audience":"` + pool + `"},"interface":"gcp-principal"}`,
	} {
		if got := jsonText(w.get("alice", path).capacity()["connection"]); got != want {
			t.Errorf("%s has the connection %s", path, got)
		}
	}
	w.gitlab.merge(2)
	w.follow()
	if file := w.gitlab.files["capacity/terraform-gcp/gcp-eu/access/x.json"]; !strings.Contains(file, `"service_uid": "`+uid+`"`) || !strings.Contains(file, pool) {
		t.Errorf("the file of the access is %q", file)
	}
	w.want(w.send("alice", http.MethodPost, accessX+"/release", "", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.exec("UPDATE capacity SET ended_at = now() WHERE kind = 'access'")

	const kept = "Google keeps the bucket and what was deleted in it for 7 days, and it is paid for until then."
	w.want(w.send("alice", http.MethodPost, capacities+"/object-storage.masters/release", "", 4), 202, "")
	var description string
	w.gitlab.edit(func() { description = w.gitlab.requests[3].description })
	if !strings.Contains(description, kept) {
		t.Errorf("the merge request of the release says %s", description)
	}
	w.gitlab.merge(4)
	w.gitlab.edit(func() {
		p := &w.gitlab.pipelines[len(w.gitlab.pipelines)-1]
		document, _ := json.Marshal(terraform.Document{
			Schema: 1, UID: uid, Capacity: "object-storage.masters", Module: "terraform-gcp", Placement: "gcp-eu", Revision: sha(p.commit), Action: "apply",
			Outcome: "succeeded", Ended: true, BeganAt: time.Now().Add(-time.Minute), EndedAt: time.Now(), Resources: []terraform.DocumentResource{},
		})
		p.job, p.name, p.uid, p.document = "success", "apply gcp-eu", uid, string(document)
	})
	w.follow()
	w.observe()
	if a := w.get("alice", capacities+"/object-storage.masters"); a.phase() != "released resources_gone" || !strings.Contains(a.raw, kept) {
		t.Errorf("after the release: %s", a.raw)
	}
}

// The catalog of v1 lists both kinds, without a connection that it has no form for.
func TestCatalogOfAStorage(t *testing.T) {
	w := newCloudWorld(t)
	w.stored()
	w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-a", "encoder", "read-only"), 2), 202, "")
	token := w.reader("backstage")
	entries := map[string]map[string]any{}
	for _, e := range w.page(w.catalog(token, catalogOfCapacities)) {
		entries[e["id"].(string)] = e
	}
	storage, access := entries["object-storage.stems"], entries["access.x"]
	if storage == nil || access == nil || storage["connection"] != nil || access["connection"] != nil {
		t.Fatalf("the catalog has %v and %v", storage, access)
	}
	if !reflect.DeepEqual(access["depends_on"], []any{"object-storage.stems", "namespace.team-a"}) || storage["provisioner"] != "terraform" {
		t.Errorf("the access depends on %v, the storage is made by %v", access["depends_on"], storage["provisioner"])
	}
	kinds := map[string]any{}
	for _, k := range w.catalog(token, catalogOfKinds).body["kinds"].([]any) {
		kinds[k.(map[string]any)["name"].(string)] = k.(map[string]any)["attachable"]
	}
	if kinds["object-storage"] != false || kinds["access"] != false || kinds["redis"] != true {
		t.Errorf("the kinds of the catalog are %v", kinds)
	}
}
