package terraform

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
)

func document() Document {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	return Document{
		Schema: 1, UID: "cap-0123456789abcdef0123456789abcdef", Capacity: "namespace.team-a", Module: "terraform", Placement: "local",
		Revision: strings.Repeat("a", 40), Action: "apply", Outcome: "succeeded", BeganAt: at, EndedAt: at.Add(time.Minute),
		Resources: []DocumentResource{{"kubernetes_namespace_v1", "this", capacity.Matching, "working"}, {"kubernetes_resource_quota_v1", "this", capacity.Absent, ""}},
	}
}

// What is written is what is read, and nothing is concluded from what is not understood.
func TestReadDocument(t *testing.T) {
	content, err := json.Marshal(document())
	if err != nil {
		t.Fatal(err)
	}
	if back, err := ReadDocument(content); err != nil || !reflect.DeepEqual(back, document()) {
		t.Errorf("read as %+v, %v", back, err)
	}
	ended := document()
	ended.Ended, ended.Action, ended.Resources = true, "finish", nil
	if err := ended.check(); err != nil {
		t.Errorf("one that ended: %v", err)
	}
	for name, change := range map[string]func(*Document){
		"a later schema":              func(d *Document) { d.Schema = 2 },
		"no id":                       func(d *Document) { d.UID = "" },
		"no such kind":                func(d *Document) { d.Capacity = "queue.x" },
		"another module":              func(d *Document) { d.Module = "argocd" },
		"no placement":                func(d *Document) { d.Placement = "" },
		"a branch for a commit":       func(d *Document) { d.Revision = "main" },
		"another action":              func(d *Document) { d.Action = "plan" },
		"no outcome":                  func(d *Document) { d.Outcome = "" },
		"no begin":                    func(d *Document) { d.BeganAt = time.Time{} },
		"an end before its begin":     func(d *Document) { d.EndedAt = d.BeganAt.Add(-time.Second) },
		"a message with details":      func(d *Document) { d.Message = strings.Repeat("é", MaxMessage+1) },
		"a resource without a type":   func(d *Document) { d.Resources[0].Type = "" },
		"a resource not read":         func(d *Document) { d.Resources[0].State = capacity.Unread },
		"no health":                   func(d *Document) { d.Resources[0].Health = "" },
		"a health it does not know":   func(d *Document) { d.Resources[0].Health = "fine" },
		"the health of an absent one": func(d *Document) { d.Resources[1].Health = "working" },
		"an end with a resource left": func(d *Document) { d.Ended = true },
		"an end by a failure":         func(d *Document) { d.Ended, d.Outcome, d.Resources = true, "failed", nil },
	} {
		d := document()
		change(&d)
		content, _ := json.Marshal(d)
		if back, err := ReadDocument(content); err == nil || !reflect.DeepEqual(back, Document{}) {
			t.Errorf("%s: read as %+v, %v", name, back, err)
		}
	}
	for name, content := range map[string][]byte{
		"a member more": append([]byte(`{"address":"10.0.0.1",`), content[1:]...),
		"nothing":       nil,
		"two of them":   append(append([]byte{}, content...), content...),
		"too much":      append(append([]byte{}, content...), strings.Repeat(" ", MaxDocument)...),
	} {
		if _, err := ReadDocument(content); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}
