package capacity

import (
	"reflect"
	"strings"
	"testing"
)

// What the description of a rabbitmq must state (capacity-rabbitmq, "Stated limits of a
// rabbitmq" and "Memory and storage of a rabbitmq"), and what the merge request of its
// release says is lost ("End of a release of a rabbitmq").
func TestRabbitmqSaysItsLimits(t *testing.T) {
	k := Lookup("rabbitmq")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the rabbitmq is released",
		"It stops accepting messages when it uses 40 percent of the memory of its plan",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "rabbitmq.a2p-rmq-NAME.svc:5672") || !strings.Contains(k.Description, "one virtual host, /") {
		t.Errorf("where it is, and what it has: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "rabbitmq.orders", "rabbitmq", "orders", Release, nil
	description := release.Description("")
	for _, lost := range []string{"**Merging destroys the rabbitmq", "its queues, its messages, its volume and its users", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}
