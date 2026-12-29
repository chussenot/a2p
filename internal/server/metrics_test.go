package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/store/storetest"
)

// numbers reads /metrics as Prometheus does: series, with the labels in their order, and values.
func (w *world) numbers() map[string]float64 {
	w.t.Helper()
	answer := httptest.NewRecorder()
	w.server.metricsHandler().ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if answer.Code != http.StatusOK {
		w.t.Fatalf("%d: %s", answer.Code, answer.Body)
	}
	found := map[string]float64{}
	for line := range strings.Lines(answer.Body.String()) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.LastIndex(line, " ")
		value, err := strconv.ParseFloat(strings.TrimSpace(line[i:]), 64)
		if err != nil {
			w.t.Fatal(err)
		}
		found[line[:i]] = value
	}
	return found
}

func about(value, want float64) bool { return value > want-60 && value < want+60 }

func TestMetrics(t *testing.T) {
	w := newWorld(t)
	jwt := "e30." + base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d}`, time.Now().Add(time.Hour).Unix())) + ".signature"
	write := func(name, content string) {
		if err := os.WriteFile(w.path(name), []byte(content+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ends", time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly))
	w.config = strings.Replace(w.config, `"username":`, fmt.Sprintf(`"token_expires_file":%q,"username":`, w.path("ends")), 1)
	w.server = w.start()

	w.gitlab.set(on(http.MethodPost, "/commits", 503), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	n := w.numbers()
	if n["a2p_deliveries_waiting"] != 1 {
		t.Errorf("%v wait to be delivered", n["a2p_deliveries_waiting"])
	}
	w.gitlab.set(nil, nil)
	w.gitlab.apply = "created"
	w.deliver(1)
	w.gitlab.merge(1)
	w.wantPhase("provisioning awaiting_execution")
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; UPDATE event SET at = now() - interval '1 hour' WHERE new_state = 'provisioning'")
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "running" })
	w.wantPhase("provisioning executing") // another reason, the same phase
	w.exec("UPDATE capacity SET observed_at = now() - interval '10 minutes'")
	w.want(w.get("alice", "/v1/capacities/namespace.none"), 200, "not_found")
	w.want(w.send("alice", "BREW", "/v1/kinds", "", 0), 405, "method_not_allowed")

	write("kube", jwt)
	n = w.numbers()
	for series, want := range map[string]float64{
		`a2p_oldest_seconds{kind="namespace",module="terraform",phase="provisioning",placement="local"}`: 3600,
		`a2p_observation_age_seconds{module="terraform"}`:                                                600,
		`a2p_evidence_max_age_seconds{placement="local"}`:                                                26 * 3600,
		`a2p_credential_expires_seconds{credential="kubernetes"}`:                                        3600,
	} {
		if !about(n[series], want) {
			t.Errorf("%s = %v, not about %v", series, n[series], want)
		}
	}
	for series, want := range map[string]float64{
		`a2p_capacities{kind="namespace",module="terraform",phase="provisioning",placement="local"}`: 1,
		`a2p_deliveries_waiting`:                                                            0,
		`a2p_delivery_oldest_seconds`:                                                       0,
		`a2p_requests_total{operation="create",outcome="outcome_unknown"}`:                  1,
		`a2p_requests_total{operation="read",outcome="not_found"}`:                          1,
		`a2p_request_duration_seconds_count{method="other",route="/v1/kinds",status="405"}`: 1,
	} {
		if n[series] != want {
			t.Errorf("%s = %v, not %v", series, n[series], want)
		}
	}
	if left := n[`a2p_credential_expires_seconds{credential="gitlab"}`]; left < 2*24*3600 || left > 3*24*3600 {
		t.Errorf("the GitLab token ends in %v", left)
	}
	if _, ok := n[`a2p_credential_expires_seconds{credential="database"}`]; ok {
		t.Error("a password without an end has one")
	}
	for _, system := range []string{"gitlab", "database"} {
		if n[fmt.Sprintf(`a2p_upstream_call_duration_seconds_count{result="ok",system=%q}`, system)] < 1 {
			t.Errorf("no call of %s was counted", system)
		}
	}

	// Nobody's name, whatever was requested.
	names := []string{"alice", "bob", w.id("alice"), w.query("SELECT name FROM capacity"), w.query("SELECT uid::text FROM capacity"), w.query("SELECT id::text FROM request")}
	labels := []string{"operation", "outcome", "method", "route", "status", "le", "kind", "module", "placement", "phase", "system", "result", "credential"}
	for series := range n {
		if !strings.HasPrefix(series, "a2p_") {
			continue // of the Go runtime
		}
		for _, name := range names {
			if strings.Contains(series, name) {
				t.Errorf("%s has the name %s", series, name)
			}
		}
		for _, label := range regexp.MustCompile(`([a-z_]+)="`).FindAllStringSubmatch(series, -1) {
			if !slices.Contains(labels, label[1]) {
				t.Errorf("%s: is the label %s one of few values, and nobody's name?", series, label[1])
			}
		}
	}

	w.want(w.get("alice", "/metrics"), 404, "not_found")
	until := func(end string) { storetest.Exec(t, w.database.URL, "ALTER ROLE a2p_server VALID UNTIL '"+end+"'") }
	until(time.Now().Add(time.Hour).Format(time.RFC3339))
	defer until("infinity")
	if left := w.numbers()[`a2p_credential_expires_seconds{credential="database"}`]; !about(left, 3600) {
		t.Errorf("the password ends in %v", left)
	}
}

// Metrics are for the time when the database is away.
func TestMetricsWithoutDatabase(t *testing.T) {
	w := newWorld(t)
	w.server.database.Close()
	n := w.numbers()
	if _, ok := n["a2p_deliveries_waiting"]; ok || n[`a2p_evidence_max_age_seconds{placement="local"}`] == 0 {
		t.Errorf("without a database: %v", n)
	}
}

// They are on their own address and nothing else is, and they end with the server.
func TestMetricsAddress(t *testing.T) {
	w := newWorld(t)
	w.server.config.MetricsListen = "127.0.0.1:0"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, ended := w.serving(ctx)
	var address string
	for range 200 {
		if lines := w.logs.lines(t, "metrics"); len(lines) > 0 {
			address = lines[0]["address"].(string)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for path, want := range map[string]int{"/metrics": 200, "/v1/kinds": 404, "/healthz": 404} {
		resp, err := http.Get("http://" + address + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	w.server.config.MetricsListen = address
	if err := w.server.Run(ctx); err == nil {
		t.Error("the port is taken, and the server says nothing")
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
	if conn, err := net.Dial("tcp", address); err == nil {
		_ = conn.Close()
		t.Error("the metrics outlive the server")
	}
}
