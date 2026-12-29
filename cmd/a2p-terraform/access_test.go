package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
