package capacity

import (
	"reflect"
	"strings"
	"testing"
)

// What the description of a kafka must state (capacity-kafka, "Stated limits of a kafka",
// "Settings of a plan of a kafka" and "Memory and storage of a kafka"), and what the merge
// request of its release says is lost ("End of a release of a kafka").
func TestKafkaSaysItsLimits(t *testing.T) {
	k := Lookup("kafka")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the kafka is released",
		"Messages are kept seven days, whatever their size",
		"segments of 64 MiB",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "kafka.a2p-kafka-NAME.svc:9092") || !strings.Contains(k.Description, "one broker") {
		t.Errorf("where it is, and what it has: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "kafka.orders", "kafka", "orders", Release, nil
	description := release.Description("")
	for _, lost := range []string{"**Merging destroys the kafka", "its topics, its messages, its volume and its users", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}
