package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// stub is a root module that makes nothing outside of its state, for a kind that only a cloud has.
func (p *project) stub(kind string) {
	p.Helper()
	dir := filepath.Join(p.dir, "modules/kubernetes", kind, "1")
	lock, err := os.ReadFile(filepath.Join(sources, "kubernetes/namespace/1/.terraform.lock.hcl")) // of the provider of the place
	if err != nil {
		p.Fatal(err)
	}
	for file, content := range map[string]string{
		"main.tf": `variable "capacity" { type = object({ service_uid = string, workloads = object({ issuer = string }) }) }
resource "terraform_data" "this" { input = "${var.capacity.service_uid} ${var.capacity.workloads.issuer}" }
output "health" { value = {} }`,
		"find/main.tf": `variable "capacity" { type = object({}) }
output "account" { value = null }
output "found" { value = {} }`,
		"root.json": "{}", ".terraform.lock.hcl": string(lock),
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o755); err != nil {
			p.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			p.Fatal(err)
		}
	}
}

func storage(uid, owner string) string {
	return fmt.Sprintf(`{"format": 2, "kind": "object-storage", "name": "stems", "uid": %q, "owner": %q, "parameters": {"plan": "standard"},
 "settings": {"root_module": 1}}`, uid, owner)
}

func access(uid, service string) string {
	return fmt.Sprintf(`{"format": 2, "kind": "access", "name": "x", "uid": %q, "owner": %q, "service_uid": %q, "settings": {"root_module": 1},
 "parameters": {"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-only"}}`, uid, owner, service)
}

// A file grants only what belongs to its owner, whoever merged it, and what it names stays while it is there.
// The reason why AWS keeps a bucket must fit into the document, whose message is what the agent reads.
func TestReasonOfAWS(t *testing.T) {
	said := "deleting S3 Bucket (" + strings.Repeat("b", 60) + "): operation error S3: DeleteBucket, https response error StatusCode: 409, RequestID: ZUO5pViznwHDXeGDdt4HTq6vcu1WvBWcGsNUsrpaTXbvNkSum4Jo, " +
		"HostID: 9Gjjt1m+cjU4OPvX9O9/8RuvnG41MRb/18Oux2o5H5MY7ISNTlXN+Dz9IG62/ILVxhAGI0qyPfg=, api error BucketNotEmpty: The bucket you tried to delete is not empty. You must delete all versions in the bucket."
	message := trouble{[]diagnostic{{Summary: said}}}.Error()
	if at := strings.Index(message, "is not empty"); at < 0 || at > terraform.MaxMessage-20 || strings.Contains(message, "RequestID") || strings.Contains(message, "HostID") {
		t.Errorf("the message is %q", message)
	}
}

func TestGrants(t *testing.T) {
	p := newProject(t)
	p.stub("object-storage")
	p.stub("access")
	p.place = strings.Replace(p.place, `"region": ""`, `"region": "", "workloads": {"issuer": "https://issuer.example.com"}`, 1)
	const bucket, grant, team = "capacity/terraform/local/object-storage/stems.json", "capacity/terraform/local/access/x.json", "terraform/platform/capacity/team-a.json"
	const done = "succeeded, terraform_data=matching working"
	inFormat1 := func(owner string) string {
		return fmt.Sprintf(`{"owner": %q, "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`, owner)
	}
	p.push(0, team, inFormat1(owner))

	refused := func(uid, message string, files ...string) {
		t.Helper()
		p.merge(1, 1, files)
		p.says(uid, "failed, access.x names "+message+": nothing is granted")
		if p.states[uid] != nil {
			t.Error("something was applied")
		}
	}
	const notIts = ", which is not the one of its owner in this placement"
	refused(uid(2), "as its service object-storage.stems"+notIts, bucket, storage(uid(1), other), grant, access(uid(2), uid(1)))
	// Released, and requested again by the same agent: the first one is meant.
	p.push(0, bucket, "", grant, "")
	p.push(0, bucket, storage(uid(3), owner))
	refused(uid(4), "as its service object-storage.stems"+notIts, grant, access(uid(4), uid(1)))
	p.push(0, grant, "")
	p.push(0, team, inFormat1(other))
	refused(uid(5), "as its namespace namespace.team-a"+notIts, grant, access(uid(5), uid(3)))
	p.push(0, grant, "", team, "")
	refused(uid(6), "a namespace that is not on main", grant, access(uid(6), uid(3)))

	p.push(0, grant, "")
	p.merge(0, 0, []string{team, inFormat1(owner), grant, access(uid(7), uid(3))})
	p.says(uid(7), done)
	if state := string(p.states[uid(7)]); !strings.Contains(state, uid(3)+" https://issuer.example.com") {
		t.Errorf("the root module did not get what it needs: %s", state)
	}
	p.merge(1, 1, []string{bucket, ""})
	p.says(uid(3), "failed, object-storage.stems is in use by "+grant+": nothing is removed")

	// What a look says does not depend on who has the namespace: the module of a2p reads that live.
	p.push(0, team, inFormat1(other))
	p.must(0, "refresh")
	p.says(uid(7), done)
	p.push(0, grant, "")
	p.says(uid(7), ended)
	p.must(0, "finish")
	p.says(uid(3), ended)
}

// The change of a role in Google Cloud was stopped between its two grants, then the state was lost, and then the access was
// released: no job knows any more which of the two to end. The file, put back, ends the former one, and the release the
// other. The provider and the root module are the real ones, but for the list of the buckets, for which the provider asks
// Google whatever its configuration says; the policy of the bucket is all that Google has here.
func TestReleaseOfTwoGrants(t *testing.T) {
	const bucket = "a2p-os-stems-000000000000"
	const pool = "projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads"
	type binding struct {
		Role      string            `json:"role"`
		Members   []string          `json:"members"`
		Condition map[string]string `json:"condition"`
	}
	policy := struct {
		Bindings []binding `json:"bindings"`
		Etag     string    `json:"etag"`
		Version  int       `json:"version"`
	}{Etag: "CAE=", Version: 3}
	for _, role := range []string{"objectViewer", "objectUser"} {
		policy.Bindings = append(policy.Bindings, binding{"roles/storage." + role, []string{"principal://iam.googleapis.com/" + pool + "/subject/system:serviceaccount:a2p-ns-team-a:encoder"},
			map[string]string{"title": uid(2), "description": owner, "expression": `resource.name.startsWith("projects/_/buckets/` + bucket + `")`}})
	}
	var mu sync.Mutex
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /storage/v1/b/" + bucket + "/iam":
		case "PUT /storage/v1/b/" + bucket + "/iam":
			policy.Bindings = nil
			if err := json.NewDecoder(r.Body).Decode(&policy); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("asked for %s %s", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(policy)
	}))
	defer google.Close()
	granted := func(want ...string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		roles := []string{}
		for _, b := range policy.Bindings {
			roles = append(roles, strings.TrimPrefix(b.Role, "roles/storage."))
		}
		if slices.Sort(roles); !slices.Equal(roles, want) {
			t.Errorf("Google has the grants %v, want %v", roles, want)
		}
	}

	p := unparallel(t)
	_, others := providers()
	if _, err := unpacked("gcp/access/1"); err != nil || others != nil {
		t.Fatal(err, others)
	}
	const listed = "data \"google_storage_buckets\" \"service\" {\n  project = var.capacity.account\n  prefix  = local.bucket\n}\n"
	for _, name := range []string{"main.tf", "find/main.tf"} {
		at := filepath.Join(p.dir, "modules/gcp/access/1", name)
		text, err := os.ReadFile(at)
		if err != nil || !strings.Contains(string(text), listed) {
			t.Fatalf("%s lists the buckets in another way: %v", name, err)
		}
		changed := strings.NewReplacer(listed, `locals {
  service = { project = var.capacity.account, buckets = [{ name = local.bucket, labels = { a2p-uid = var.capacity.service_uid } }] }
}
`, "data.google_storage_buckets.service", "local.service").Replace(string(text))
		if err := os.WriteFile(at, []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("A2P_ID_TOKEN", "of.the.job")
	t.Setenv("CI_PIPELINE_ID", "1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1") // all is unpacked, and what asks the true Google fails
	place, _ := json.Marshal(object{
		"provider": "gcp", "account": "a2p-dev", "region": "europe-west1", "workloads": object{"pool": pool}, "federation": "//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-gitlab/providers/gitlab",
		"roles": object{"plan": "a2p-plan@a2p-dev.iam.gserviceaccount.com", "apply": "a2p-apply@a2p-dev.iam.gserviceaccount.com"},
		"terraform": object{
			"backend":  object{"http": object{"address": p.URL + "/state/{uid}", "retry_max": 0}},
			"provider": object{"google": object{"storage_custom_endpoint": google.URL + "/storage/v1/", "access_token": "of-the-job", "project": "a2p-dev", "batching": object{"enable_batching": false}}},
		},
	})
	p.place = string(place)
	const grant = "capacity/terraform-gcp/local/access/x.json"
	const target = `, "target": {"account": "a2p-dev", "region": "europe-west1", "audience": "//iam.googleapis.com/` + pool + `/providers/cluster"}, "settings"`
	writes := strings.NewReplacer(`, "settings"`, target, "read-only", "read-write").Replace(access(uid(2), uid(1)))
	p.commit("capacity/terraform-gcp/local/object-storage/stems.json", strings.Replace(storage(uid(1), owner), `,
 "settings"`, target, 1), file("team-a"), namespace("team-a", uid(3), 5, 1), grant, writes)
	p.push(1, grant, "")
	p.says(uid(2), "failed, google_storage_bucket_iam_member.this would be made or removed before the release")
	granted("objectUser", "objectViewer")
	p.push(0, grant, writes)
	granted("objectUser") // and not twice: the module says the same as the grants above
	p.push(0, grant, "")
	p.says(uid(2), ended)
	granted()
}
