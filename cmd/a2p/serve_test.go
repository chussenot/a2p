package main

import (
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/store/storetest"
)

// What stops the start: serve answers with 1 and says why, without the connection string.
func TestServeRefuses(t *testing.T) {
	db := storetest.New(t)
	token := write(t, "a token")
	cluster := httptest.NewTLSServer(nil)
	cluster.Close()
	ca := write(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cluster.Certificate().Raw})))
	elsewhere := *db.URL
	elsewhere.Host = "127.0.0.1:1"
	serve := func(file, database, more string) (int, string) {
		config := write(t, fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
			"gitlab":{"url":"https://gitlab.example","project_id":7,"username":"a2p-server","token_file":%q},
			"kubernetes":{"url":"https://kubernetes.example","ca_file":%q,"token_file":%q},
			"database":{"url_file":%q}%s}`, file, ca, token, database, more))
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
	} {
		code, stderr := serve(c.token, c.database, c.more)
		password, _ := db.URL.User.Password()
		if code != 1 || !strings.Contains(stderr, c.want) || strings.Contains(stderr, password) {
			t.Errorf("%s: exit %d, stderr %q; want 1 and %q", name, code, strings.ReplaceAll(stderr, password, "PASSWORD"), c.want)
		}
	}
}
