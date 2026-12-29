package capacity

import (
	"reflect"
	"strings"
	"testing"
)

// What the description of a mysql must state (capacity-mysql, "Stated limits of a mysql",
// "What an agent must know of a mysql" and "Memory and storage of a mysql"), and what the
// merge request of its release says is lost ("End of a release of a mysql").
func TestMysqlSaysItsLimits(t *testing.T) {
	k := Lookup("mysql")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the mysql is released",
		"The name of an attachment to it has 28 characters at most",
		"defined through an attachment fails after the release of that attachment until it is made again",
		"A client that refuses TLS must ask for the server's public key",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "mysql.a2p-mysql-NAME.svc:3306") || !strings.Contains(k.Description, "one database, app") {
		t.Errorf("where it is, and what it has: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "mysql.orders", "mysql", "orders", Release, nil
	description := release.Description("")
	for _, lost := range []string{"**Merging destroys the mysql", "its database, its volume and its accounts", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}

// MySQL limits an account to 32 characters, so the name of an attachment to a mysql has 28 at
// most (capacity-mysql, "Attachment to a mysql"); that of an attachment to another service has 40.
func TestNameOfAnAttachmentToAMysql(t *testing.T) {
	long := strings.Repeat("a", 29)
	toMysql, toRedis := Parameters{"service": "mysql.orders", "namespace": "team-a"}, Parameters{"service": "redis.orders", "namespace": "team-a"}
	if problems := Attachment.CheckName(long, toMysql); len(problems) != 1 || problems[0].Path != "$.name" || !strings.Contains(problems[0].Content, "28") {
		t.Errorf("29 characters: %v", problems)
	}
	if problems := Attachment.CheckName(long[1:], toMysql); len(problems) != 0 {
		t.Errorf("28 characters: %v", problems)
	}
	if problems := Attachment.CheckName(strings.Repeat("a", 40), toRedis); len(problems) != 0 {
		t.Errorf("40 characters, for a redis: %v", problems)
	}
	if problems := Lookup("mysql").CheckName(strings.Repeat("a", 40), Parameters{"plan": "small"}); len(problems) != 0 {
		t.Errorf("the name of the mysql itself: %v", problems)
	}
}
