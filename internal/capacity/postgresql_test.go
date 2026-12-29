package capacity

import (
	"reflect"
	"strings"
	"testing"
)

// What the description of a postgresql must state (capacity-postgresql, "Stated limits of a
// postgresql" and "Memory and storage of a postgresql"), and what the merge request of its
// release says is lost ("End of a release of a postgresql").
func TestPostgresqlSaysItsLimits(t *testing.T) {
	k := Lookup("postgresql")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the postgresql is released",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "postgresql.a2p-pg-NAME.svc:5432") || !strings.Contains(k.Description, "one database, app") {
		t.Errorf("where it is, and what it has: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "postgresql.orders", "postgresql", "orders", Release, nil
	description := release.Description("")
	for _, lost := range []string{"**Merging destroys the postgresql", "its database, its volume and its roles", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}
