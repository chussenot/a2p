package server

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// observed compares what an agent is told of a Capacity with testdata/observed.json: phase, reason,
// every condition with its source and message, and the resources. The file was written before the
// engines had packages of their own, and no change of those may make a difference. A new row adds
// its answer, which the failure prints.
func (w *world) observed(t *testing.T, a reply) {
	t.Helper()
	content, err := os.ReadFile("testdata/observed.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(content, &all); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if entry := all[t.Name()]; entry != nil {
		if err := json.Compact(&want, entry); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.told(a); got != want.String() {
		t.Errorf("the answer is not that of testdata/observed.json:\n%q: %s", t.Name(), got)
	}
}

// told is the evidence in an answer, without what differs from one run to the next.
func (w *world) told(a reply) string {
	c := a.capacity()
	for _, condition := range c["conditions"].([]any) {
		for member := range condition.(map[string]any) {
			if strings.HasSuffix(member, "_at") || strings.HasSuffix(member, "_time") {
				delete(condition.(map[string]any), member)
			}
		}
	}
	content, err := json.Marshal(map[string]any{"phase": a.phase(), "conditions": c["conditions"], "resources": c["resources"]})
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.NewReplacer(w.gitlab.URL, "GITLAB", w.id("alice"), "ALICE").Replace(string(content))
}
