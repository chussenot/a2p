package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/store/storetest"
)

// What stops the start: serve answers with 1 and says why, without the connection string.
func TestServeRefuses(t *testing.T) {
	db := storetest.New(t)
	token := write(t, "a token")
	elsewhere := *db.URL
	elsewhere.Host = "127.0.0.1:1"
	serve := func(file, database, more string) (int, string) {
		config := write(t, fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
			"gitlab":{"url":"https://gitlab.example","project_id":7,"username":"a2p-server","token_file":%q},
			"kubernetes":{"url":"https://kubernetes.example","ca_file":%q,"token_file":%q},
			"database":{"url_file":%q}%s}`, file, token, token, database, more))
		code, _, stderr := a2p(t, "", "serve", "--config", config)
		return code, stderr
	}
	for name, c := range map[string]struct{ token, database, more, want string }{
		"schema older than the program": {token, db.ServerFile, "", "run a2p database migrate"},
		"database out of reach":         {token, write(t, elsewhere.String()), "", "failed to connect"},
		"no connection string":          {token, token + ".absent", "", token + ".absent"},
		"agents in the file":            {token, db.ServerFile, `,"agents":[{"name":"alice"}]`, "a2p agent import"},
		"unreadable token file":         {token + ".absent", db.ServerFile, "", token + ".absent"},
		"empty token file":              {os.DevNull, db.ServerFile, "", os.DevNull},
		"placement without a region":    {token, db.ServerFile, `,"placements":[{"name":"a","provider":"aws","account":"123456789012","residency":"eu","environment":"x"}]`, `placement "a": region must have`},
		"offering without a module":     {token, db.ServerFile, `,"offerings":[{"kind":"redis","plan":"tiny","module":"helm","placements":["local"],"description":"x"}]`, `offering redis.tiny: there is no module "helm"`},
		"offering that cannot be made":  {token, db.ServerFile, `,"offerings":[{"kind":"cache","module":"argocd","placements":["local"]}]`, "offering cache: the module argocd cannot make the kind cache in local"},
		"typing error in an offering":   {token, db.ServerFile, `,"offerings":[{"kind":"redis","plans":"tiny"}]`, "plans"},
		"setting that is a list":        {token, db.ServerFile, `,"offerings":[{"kind":"redis","settings":{"memory_mib":[64]}}]`, "memory_mib"},
	} {
		code, stderr := serve(c.token, c.database, c.more)
		password, _ := db.URL.User.Password()
		if code != 1 || !strings.Contains(stderr, c.want) || strings.Contains(stderr, password) {
			t.Errorf("%s: exit %d, stderr %q; want 1 and %q", name, code, strings.ReplaceAll(stderr, password, "PASSWORD"), c.want)
		}
	}
}

// A program that lacks what made a Capacity that lives does not serve it: it would call it released.
func TestLivingCapacityWithoutItsModule(t *testing.T) {
	db := storetest.New(t)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	storetest.Exec(t, db.URL, `WITH a AS (INSERT INTO agent (id, name, owner, description, status) VALUES ('agt-1', 'alice', 'Team alice', 'An agent', 'suspended') RETURNING id)
		INSERT INTO capacity (uid, kind, name, agent_id, module, format, ended_at) SELECT 'cap-' || v.name, 'namespace', v.name, a.id, v.module, v.format, v.ended_at FROM a,
		       (VALUES ('x', 'terraform', 3, NULL::timestamptz), ('y', 'later', 1, NULL), ('z', 'later', 1, NULL), ('former', NULL, NULL, NULL), ('ended', 'ended', 1, now())) AS v (name, module, format, ended_at)`)
	file := write(t, "a token")
	config := write(t, fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
		"gitlab":{"url":"https://gitlab.example","project_id":7,"username":"a2p-server","token_file":%q},
		"kubernetes":{"url":"https://kubernetes.example","ca_file":%[1]q,"token_file":%[1]q},"database":{"url_file":%q}}`, file, db.ServerFile))
	const want = "a2p: living Capacities that need the module later and its format 1, which this program does not have: 2\n" +
		"living Capacities that need the module terraform and its format 3, which this program does not have: 1\n"
	for _, args := range [][]string{{"serve", "--config", config}, {"registry", "import", "--config", config}} {
		if code, stdout, stderr := a2p(t, db.AdminFile, args...); code != 1 || stdout != "" || stderr != want {
			t.Errorf("%v: exit %d, %q, %q", args, code, stdout, stderr)
		}
	}
}

// A program that was built with a kind and without its module does nothing at all, neither as a server
// nor for an administrator: the files do not exist, and are not asked for.
func TestKindWithoutAModule(t *testing.T) {
	t.Setenv(withKind, "later")
	file := write(t, "a token")
	config := write(t, strings.ReplaceAll(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
		"gitlab":{"url":"https://gitlab.example","project_id":7,"username":"a2p-server","token_file":"/none"},
		"kubernetes":{"url":"https://kubernetes.example","ca_file":"/none","token_file":"/none"},"database":{"url_file":"/none"}}`, "/none", file))
	for _, args := range [][]string{{"serve", "--config", config}, {"registry", "import", "--config", config}} {
		if code, stdout, stderr := a2p(t, "/none", args...); code != 1 || stdout != "" || stderr != "a2p: later has no module\n" {
			t.Errorf("%v: exit %d, %q, %q", args, code, stdout, stderr)
		}
	}
}
