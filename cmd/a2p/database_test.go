package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/chussenot/a2p/internal/store/storetest"
)

func TestDatabase(t *testing.T) {
	db := storetest.New(t)
	a2p := func(command, file string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"database", command, "--database", file}, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	// check runs a command and wants some text on each output.
	check := func(command, file string, wantCode int, wantStdout, wantStderr string) {
		t.Helper()
		code, stdout, stderr := a2p(command, file)
		if code != wantCode || !strings.Contains(stdout, wantStdout) || !strings.Contains(stderr, wantStderr) || wantStderr == "" && stderr != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %d, %q, %q", command, code, stdout, stderr, wantCode, wantStdout, wantStderr)
		}
	}
	check("status", db.AdminFile, 1, "missing 0001_schema_migration", "run a2p database migrate")
	check("migrate", db.File(t, db.AdminName, "wr0ng-one"), 1, "", "password authentication failed")

	// Two at once, on an empty database.
	var both sync.WaitGroup
	outputs := make([]string, 2)
	for i := range outputs {
		both.Go(func() {
			code, stdout, stderr := a2p("migrate", db.AdminFile)
			if code != 0 {
				t.Errorf("migrate: exit %d, %s", code, stderr)
			}
			outputs[i] = stdout
		})
	}
	both.Wait()
	if got := strings.Count(strings.Join(outputs, ""), "applied 0001_schema_migration"); got != 1 {
		t.Errorf("the first migration was applied %d times: %q", got, outputs)
	}

	check("migrate", db.AdminFile, 0, "nothing to apply", "")
	check("status", db.AdminFile, 0, "schema_migration: 11 records", "")
	check("status", db.ServerFile, 1, "", "a2p_server is not an administrator")
}
