package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

const (
	catalogOfCapacities = "/catalog/v1/capacities"
	catalogOfKinds      = "/catalog/v1/kinds"
)

// reader makes a reader as a2p reader create does, and returns its token.
func (w *world) reader(name string) string {
	w.t.Helper()
	_, token, err := store.CreateReader(w.t.Context(), w.admin, store.Reader{Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	return token
}

// catalogRequest is a call of the catalog: a token, or none, and no UCP-Agent.
func catalogRequest(method, path, token string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func (w *world) catalog(token, path string) reply {
	return send(w.server, catalogRequest(http.MethodGet, path, token))
}

// page is the Capacities of one answer of the catalog, which must be a success with nothing
// but them and, on every page but the last, next.
func (w *world) page(a reply) []map[string]any {
	w.t.Helper()
	w.want(a, 200, "")
	list, ok := a.body["capacities"].([]any)
	if _, more := a.body["next"]; !ok || len(a.body) != map[bool]int{false: 1, true: 2}[more] {
		w.t.Fatalf("not a page of the catalog: %s", a.raw)
	}
	entries := make([]map[string]any, len(list))
	for i := range list {
		entries[i] = list[i].(map[string]any)
	}
	return entries
}

// traverse follows next until it is absent, and returns every Capacity it was given.
func (w *world) traverse(token, first string) []map[string]any {
	w.t.Helper()
	var all []map[string]any
	for path, pages := first, 0; ; pages++ {
		a := w.catalog(token, path)
		all = append(all, w.page(a)...)
		next, more := a.body["next"].(string)
		if !more {
			return all
		}
		if pages > 100 || next == "" {
			w.t.Fatalf("the traversal does not end: %s", a.raw)
		}
		limit := ""
		if _, query, found := strings.Cut(first, "?"); found {
			limit = "&" + query
		}
		path = catalogOfCapacities + "?after=" + next + limit
	}
}

func idsOf(entries []map[string]any) string {
	var ids []string
	for _, e := range entries {
		ids = append(ids, fmt.Sprint(e["id"]))
	}
	return strings.Join(ids, " ")
}

// entry is one Capacity of the whole catalog, or nil.
func (w *world) entry(token, id string) map[string]any {
	w.t.Helper()
	for _, e := range w.traverse(token, catalogOfCapacities) {
		if e["id"] == id {
			return e
		}
	}
	return nil
}

// sameAsOwner fails unless the catalog says of a Capacity what its owner reads of it: the
// parameters, the phase, the reason, and when it was observed.
func (w *world) sameAsOwner(token, owner, id string) map[string]any {
	w.t.Helper()
	e, own := w.entry(token, id), w.get(owner, capacities+"/"+id).capacity()
	if e == nil || own == nil {
		w.t.Fatalf("%s: the catalog has %v, and %s reads %v", id, e, owner, own)
	}
	for _, member := range []string{"id", "kind", "name", "provisioner", "parameters", "phase", "reason", "observed_at"} {
		// Its owner is told when it was made until somebody has looked.
		if _, has := e[member]; !reflect.DeepEqual(e[member], own[member]) && (has || member != "observed_at") {
			w.t.Errorf("%s: %s is %v in the catalog, and %v for its owner", id, member, e[member], own[member])
		}
	}
	if !reflect.DeepEqual(e["owner"], map[string]any{"id": w.id(owner), "name": owner}) {
		w.t.Errorf("%s: the owner is %v", id, e["owner"])
	}
	return e
}

// everything is each row of each table.
func (w *world) everything() string {
	w.t.Helper()
	var all strings.Builder
	for table := range strings.SplitSeq(w.query("SELECT string_agg(tablename, ',' ORDER BY tablename) FROM pg_tables WHERE schemaname = 'public'"), ",") {
		all.WriteString(table + "\n" + w.query("SELECT coalesce(string_agg(r::text, E'\\n' ORDER BY r::text), '') FROM "+table+" r") + "\n")
	}
	return all.String()
}

// The catalog lists every living Capacity, of every agent, with its owner, and the kinds.
func TestCatalogOfTwoAgents(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	if a := w.catalog(token, catalogOfCapacities); a.status != 200 || a.raw != `{"capacities":[]}`+"\n" || a.header.Get("Content-Type") != "application/json" {
		t.Errorf("an empty catalog: %d %s", a.status, a.raw)
	}
	w.ready()
	w.want(w.send("bob", http.MethodPost, capacities, with("his", small), 2), 202, "")
	a := w.catalog(token, catalogOfCapacities)
	if got := idsOf(w.page(a)); got != "namespace.his namespace.team-a" || a.body["next"] != nil {
		t.Fatalf("the catalog has %q: %s", got, a.raw)
	}
	// Not an operation of the capability: no envelope, and no header was needed.
	if strings.Contains(a.raw, `"ucp"`) {
		t.Errorf("an envelope: %s", a.raw)
	}
	own := w.get("alice", teamA).capacity()
	want := map[string]any{
		"id": "namespace.team-a", "kind": "namespace", "name": "team-a", "owner": map[string]any{"id": w.id("alice"), "name": "alice"},
		"provisioner": "terraform", "parameters": map[string]any{"cpu_millicores": 500.0, "memory_mib": 512.0, "pods": 5.0},
		"phase": "ready", "reason": "observed", "observed_at": own["observed_at"], "on_main": true, "depends_on": []any{},
		"merge_request": own["change"].(map[string]any)["url"],
	}
	if got := w.sameAsOwner(token, "alice", "namespace.team-a"); !reflect.DeepEqual(got, want) || want["merge_request"] == "" {
		t.Errorf("team-a is %v, want %v", got, want)
	}
	his := w.sameAsOwner(token, "bob", "namespace.his")
	if his["phase"] != "requested" || his["reason"] != "awaiting_merge" || his["on_main"] != false || his["merge_request"] == nil || his["connection"] != nil {
		t.Errorf("an open creation: %v", his)
	}
	// The name of an owner is the one it has now; its id stays.
	if _, err := store.UpdateAgent(t.Context(), w.admin, "bob", store.AgentChanges{Name: new("robert")}); err != nil {
		t.Fatal(err)
	}
	if owner := w.entry(token, "namespace.his")["owner"].(map[string]any); owner["name"] != "robert" || owner["id"] != his["owner"].(map[string]any)["id"] {
		t.Errorf("the owner after its new name: %v", owner)
	}
	// A file of main that a2p does not understand: its owner is answered not_found, and it is not listed.
	w.exec(`UPDATE capacity SET observation = observation || '{"parameters":null}' WHERE name = 'team-a'`)
	w.want(w.get("alice", teamA), 200, "not_found")
	if got := idsOf(w.traverse(token, catalogOfCapacities)); got != "namespace.his" {
		t.Errorf("the catalog has %q", got)
	}

	// The kinds are those that somebody offers, whatever an agent may request: alice has one.
	later := addLater(t, ucp.Version20261225)
	w.server = w.start()
	kinds := w.catalog(token, catalogOfKinds)
	w.want(kinds, 200, "")
	list := kinds.body["kinds"].([]any)
	offered := slices.DeleteFunc(slices.Clone(capacity.Kinds()), func(k *capacity.Kind) bool { return k.Declared }) // by nobody here
	if len(kinds.body) != 1 || len(list) != len(offered) || len(list) < 7 {
		t.Fatalf("kinds: %s", kinds.raw)
	}
	for i, k := range offered {
		want := map[string]any{"name": k.Name, "description": k.Description, "provisioner": ofTheCode().For(k.Name).Describe().Engine, "attachable": k.ConnectsBy == "attachment"}
		if !reflect.DeepEqual(list[i], want) {
			t.Errorf("the kind %s is %v", k.Name, list[i])
		}
	}
	if last := list[len(list)-1].(map[string]any); last["name"] != later.Name || !strings.Contains(kinds.raw, `"name":"redis","description":`) ||
		!strings.Contains(kinds.raw, `"name":"namespace","description":"A Kubernetes namespace`) || strings.Count(kinds.raw, `"attachable":true`) < 2 ||
		strings.Count(kinds.raw, `"attachable":false`) < 4 {
		t.Errorf("kinds: %s", kinds.raw)
	}
}

// From the acceptance of a creation until the end was observed: a creation that did not reach
// GitLab yet is there, one that was rejected or released is not.
func TestCatalogHasTheLiving(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	e := w.sameAsOwner(token, "alice", "namespace.team-a")
	if _, has := e["merge_request"]; has || e["on_main"] != false || e["phase"] != "requested" {
		t.Errorf("not delivered yet: %v", e)
	}
	// A request that was never submitted counts as never made: its owner is answered not_found.
	w.exec("UPDATE request SET status = 'not_submitted'")
	w.want(w.get("alice", teamA), 200, "not_found")
	if a := w.catalog(token, catalogOfCapacities); len(w.page(a)) != 0 {
		t.Errorf("with a creation that was never submitted: %s", a.raw)
	}
	w.exec("UPDATE request SET status = 'queued'")
	w.deliver(1)
	if e := w.sameAsOwner(token, "alice", "namespace.team-a"); e["merge_request"] == nil || e["on_main"] != false {
		t.Errorf("delivered: %v", e)
	}
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	// So does a change: the latest request is the creation again.
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.change("alice", 9), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	if e := w.sameAsOwner(token, "alice", "namespace.team-a"); e["merge_request"] != nil || e["on_main"] != true {
		t.Errorf("with a change that is not delivered: %v", e)
	}
	w.exec("UPDATE request SET status = 'not_submitted' WHERE status = 'queued'")
	if e := w.sameAsOwner(token, "alice", "namespace.team-a"); !strings.HasSuffix(fmt.Sprint(e["merge_request"]), "/merge_requests/1") {
		t.Errorf("with a change that was never submitted: %v", e)
	}

	// Rejected: its creation never was.
	w.want(w.send("bob", http.MethodPost, capacities, with("his", small), 2), 202, "")
	if got := idsOf(w.traverse(token, catalogOfCapacities)); got != "namespace.his namespace.team-a" {
		t.Errorf("the catalog has %q", got)
	}
	w.state(2, "closed")
	w.follow()
	if got := idsOf(w.traverse(token, catalogOfCapacities)); got != "namespace.team-a" {
		t.Errorf("after a rejection the catalog has %q", got)
	}

	// Released: there with its release open, then merged, until nothing is left.
	w.want(w.release("alice", 3), 202, "")
	open := w.sameAsOwner(token, "alice", "namespace.team-a")
	if url := w.get("alice", teamA).capacity()["change"].(map[string]any)["url"]; open["merge_request"] != url || open["on_main"] != true {
		t.Errorf("with its release open: %v, and the merge request of the release is %v", open, url)
	}
	w.gitlab.merge(3)
	w.follow()
	w.wantPhase("releasing awaiting_provider")
	if e := w.sameAsOwner(token, "alice", "namespace.team-a"); e["phase"] != "releasing" || e["on_main"] != false {
		t.Errorf("while it is released: %v", e)
	}
	w.kube.remove()
	w.wantPhase("released resources_gone")
	if a := w.catalog(token, catalogOfCapacities); len(w.page(a)) != 0 {
		t.Errorf("after the end was observed: %s", a.raw)
	}
}

// What an attachment depends on, what a Capacity is used from, and a Capacity that nobody has
// looked at yet. References only: no value of a Secret, no token, no key.
func TestCatalogLinks(t *testing.T) {
	w := newAttachmentWorld(t)
	token := w.reader("backstage")
	w.readyAttachment()
	if got := idsOf(w.traverse(token, catalogOfCapacities)); got != "attachment.x namespace.team-a namespace.team-b redis.orders redis.stock" {
		t.Fatalf("the catalog has %q", got)
	}
	x := w.sameAsOwner(token, "alice", "attachment.x")
	secret := map[string]any{"secret": map[string]any{"namespace": "a2p-ns-team-a", "name": "a2p-att-cache", "keys": []any{"host", "port", "username", "password", "url", "rotation"}}}
	if !reflect.DeepEqual(x["depends_on"], []any{"redis.orders", "namespace.team-a"}) || !reflect.DeepEqual(x["connection"], secret) ||
		x["phase"] != "ready" || x["merge_request"] != w.get("alice", attachmentX).capacity()["change"].(map[string]any)["url"] {
		t.Errorf("the attachment: %v", x)
	}
	// A redis and a namespace name nothing. These were never observed, and have no merge request.
	redis := w.sameAsOwner(token, "alice", "redis.orders")
	wantRedis := map[string]any{
		"id": "redis.orders", "kind": "redis", "name": "orders", "owner": map[string]any{"id": w.id("alice"), "name": "alice"}, "provisioner": "argocd",
		"parameters": map[string]any{"plan": "small"}, "phase": "unknown", "reason": "not_observed", "on_main": true,
		"connection": map[string]any{"host": "redis.a2p-redis-orders.svc", "port": 6379.0}, "depends_on": []any{},
	}
	if !reflect.DeepEqual(redis, wantRedis) {
		t.Errorf("a redis before its first observation: %v, want %v", redis, wantRedis)
	}
	ns := w.entry(token, "namespace.team-b")
	if _, has := ns["observed_at"]; has || ns["phase"] != "unknown" || ns["reason"] != "not_observed" || ns["connection"] != nil ||
		!reflect.DeepEqual(ns["depends_on"], []any{}) || ns["owner"].(map[string]any)["name"] != "bob" {
		t.Errorf("a namespace before its first observation: %v", ns)
	}
	// Its owner reads the same phase and reason of it, and the time it was made.
	if own := w.get("bob", capacities+"/namespace.team-b"); own.phase() != "unknown not_observed" || own.capacity()["observed_at"] == nil {
		t.Errorf("its owner reads %s", own.raw)
	}

	kube := w.kube.calls
	raw := w.catalog(token, catalogOfCapacities).raw + w.catalog(token, catalogOfKinds).raw
	for _, secret := range []string{token, strings.TrimPrefix(token, "a2pr_"), digestOf(token), "token-alice", digestOf("token-alice"), key(1), "gitlab-secret", "kube-secret"} {
		if strings.Contains(raw, secret) {
			t.Errorf("an answer has %q", secret)
		}
	}
	// The keys of a Secret are named; nothing was read for them.
	if w.kube.calls != kube || !strings.Contains(raw, `"keys":["host","port","username","password","url","rotation"]`) {
		t.Errorf("%d calls to Kubernetes for %s", w.kube.calls-kube, raw)
	}
}

// Until somebody has looked, as in a registry that was just taken over from GitLab: unknown,
// not_observed and no time, for a creation that is open and for one that was merged.
func TestCatalogBeforeTheFirstObservation(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.want(w.create("alice", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("on-main", small), 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	forget(w)
	w.taken()
	w.kube.fail(500)
	for id, owner := range map[string]string{"namespace.team-a": "alice", "namespace.on-main": "bob"} {
		e := w.sameAsOwner(token, owner, id)
		if _, has := e["observed_at"]; has || e["phase"] != "unknown" || e["reason"] != "not_observed" || e["on_main"] != (owner == "bob") ||
			e["parameters"].(map[string]any)["pods"] != 5.0 || !strings.HasSuffix(fmt.Sprint(e["merge_request"]), "/merge_requests/"+map[bool]string{false: "1", true: "2"}[owner == "bob"]) {
			t.Errorf("%s before its first observation: %v", id, e)
		}
	}
	// The first observation gives it a phase and a time.
	w.kube.fail(0)
	w.observe()
	if e := w.sameAsOwner(token, "alice", "namespace.team-a"); e["phase"] != "requested" || e["reason"] != "awaiting_merge" || e["observed_at"] == nil {
		t.Errorf("after its first observation: %v", e)
	}
}

// The version of the owner's profile plays no part: an entry is what an inspection in the
// latest version gives.
func TestCatalogOfAFormerVersion(t *testing.T) {
	w := newRedisWorld(t)
	token := w.reader("backstage")
	w.readyRedis()
	before := w.sameAsOwner(token, "alice", "redis.x")
	declare(t, ucp.Version20261224)
	w.server = w.start()
	if got := w.listed("alice"); got != "" {
		t.Errorf("with a profile of 2026-12-24, alice lists %q", got)
	}
	w.want(w.get("alice", redisX), 200, "not_found")
	e := w.entry(token, "redis.x")
	if !reflect.DeepEqual(e, before) || e["phase"] != "ready" || e["connection"].(map[string]any)["host"] != "redis.a2p-redis-x.svc" {
		t.Errorf("the redis of an owner of the former version: %v, before %v", e, before)
	}
}

// Pages: limit, after and next, the order, and what is refused. The token comes first.
func TestCatalogPages(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	for _, agent := range []string{"alice", "bob"} {
		w.policy(agent, `{"max_open_changes":20,"kinds":{"namespace":{},"gitlab-group":{},"cache":{}}}`)
	}
	requests := 0
	ask := func(agent, body string) int {
		t.Helper()
		requests++
		w.want(w.send(agent, http.MethodPost, capacities, body, requests), 202, "")
		return requests
	}
	ask("alice", with("a", small))
	b := ask("bob", with("b", small))
	ask("alice", with("c", small))
	ask("bob", with("d", small))
	ask("alice", createGroup)
	x := ask("bob", createCache)
	const all = "cache.x gitlab-group.data namespace.a namespace.b namespace.c namespace.d"

	for _, query := range []string{"", "?limit=1", "?limit=2", "?limit=5", "?limit=6", "?limit=7", "?limit=500", "?limit=100"} {
		if got := idsOf(w.traverse(token, catalogOfCapacities+query)); got != all {
			t.Errorf("%q gives %q", query, got)
		}
	}
	first := w.catalog(token, catalogOfCapacities+"?limit=2")
	if got := idsOf(w.page(first)); got != "cache.x gitlab-group.data" || first.body["next"] == nil {
		t.Fatalf("the first page of two: %s", first.raw)
	}
	// The last page has no next, also when it is full.
	if a := w.catalog(token, catalogOfCapacities+"?limit=6"); len(w.page(a)) != 6 || a.body["next"] != nil {
		t.Errorf("a page with everything: %s", a.raw)
	}
	// An unknown parameter is ignored, and the first value of a repeated one counts.
	if a := w.catalog(token, catalogOfCapacities+"?kind=namespace&owner=alice&phase=ready"); idsOf(w.page(a)) != all {
		t.Errorf("with unknown parameters: %s", a.raw)
	}
	if a := w.catalog(token, catalogOfCapacities+"?limit=1&limit=0&limit=x"); idsOf(w.page(a)) != "cache.x" {
		t.Errorf("a limit given three times: %s", a.raw)
	}
	next := fmt.Sprint(first.body["next"])
	if a := w.catalog(token, catalogOfCapacities+"?limit=1&after="+next+"&after=x"); idsOf(w.page(a)) != "namespace.a" {
		t.Errorf("after given twice: %s", a.raw)
	}

	// A limit is not rounded, and a cursor is the next of a page.
	for _, query := range []string{
		"limit=%zz", "limit=2;x", "after=%zz", "limit=0", "limit=501", "limit=-1", "limit=", "limit=x", "limit=1.5", "limit=1e2", "limit=99999999999999999999", "limit=0&limit=1",
		"after=", "after=x", "after=%21%21", "after=namespace.a", "after=" + base64.RawURLEncoding.EncodeToString([]byte("namespace")),
		"after=" + base64.RawURLEncoding.EncodeToString([]byte("namespace.A")), "after=" + base64.StdEncoding.EncodeToString([]byte("namespace.a")) + "=",
	} {
		a := w.catalog(token, catalogOfCapacities+"?"+query)
		if a.status != 400 || a.code() != "invalid_request" || len(a.body) != 2 || a.body["content"] == "" {
			t.Errorf("%s: %d %s", query, a.status, a.raw)
		}
		// The token is checked before the parameters.
		for _, other := range []string{"", "wrong", "token-alice"} {
			if a := w.catalog(other, catalogOfCapacities+"?"+query); a.status != 401 || a.code() != "unauthorized" || a.header.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s with the token %q: %d %s", query, other, a.status, a.raw)
			}
		}
	}
	// A position that is not a Capacity any more, or never was, is one all the same.
	if a := w.catalog(token, catalogOfCapacities+"?after="+base64.RawURLEncoding.EncodeToString([]byte("namespace.bb"))); idsOf(w.page(a)) != "namespace.c namespace.d" {
		t.Errorf("after a name that nothing has: %s", a.raw)
	}
	if a := w.catalog(token, catalogOfCapacities+"?after="+base64.RawURLEncoding.EncodeToString([]byte("zzz.z"))); len(w.page(a)) != 0 || a.body["next"] != nil {
		t.Errorf("after the last one: %s", a.raw)
	}

	// Ended and requested again during a traversal: bob's cache.x was given, bob's namespace.b
	// was not. Both end, and alice gets both names.
	for _, number := range []int{b, x} {
		w.state(number, "closed")
	}
	w.follow()
	ask("alice", with("b", small))
	ask("alice", createCache)
	rest := w.traverse(token, catalogOfCapacities+"?after="+next+"&limit=2")
	if got := idsOf(rest); got != "namespace.a namespace.b namespace.c namespace.d" {
		t.Errorf("the rest of the traversal is %q", got)
	}
	if owner := rest[1]["owner"].(map[string]any)["name"]; owner != "alice" {
		t.Errorf("namespace.b is given in the state of %v", owner)
	}
	if got := w.traverse(token, catalogOfCapacities); idsOf(got) != all || got[0]["owner"].(map[string]any)["name"] != "alice" {
		t.Errorf("another traversal gives %q", idsOf(got))
	}
}

// statements keeps the SQL of every statement of a connection pool.
type statements struct {
	mu  sync.Mutex
	sql []string
}

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sql = append(s.sql, d.SQL)
	return ctx
}

func (s *statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Every statement for a reader, the one that finds it included, is in one transaction that
// PostgreSQL opened read-only. internal/store proves that a statement that writes fails there.
func TestCatalogReadsInOneReadOnlyTransaction(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	seen := &statements{}
	c := w.server.catalog.database.Config()
	c.BeforeConnect = nil // it would put the configuration of the file back
	c.ConnConfig.Tracer = seen
	pool, err := pgxpool.NewWithConfig(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	w.server.catalog.database = pool
	before := w.everything()
	for path, selections := range map[string]int{catalogOfCapacities: 3, catalogOfKinds: 1, catalogOfCapacities + "?limit=0": 1} {
		seen.sql = nil
		if a := w.catalog(token, path); a.status != 200 && a.status != 400 {
			t.Fatalf("%s: %d %s", path, a.status, a.raw)
		}
		sql := seen.sql
		if len(sql) != selections+2 || sql[0] != "begin isolation level repeatable read read only" || !slices.Contains([]string{"commit", "rollback"}, sql[len(sql)-1]) {
			t.Fatalf("%s: the statements are %q", path, sql)
		}
		for _, statement := range sql[1 : len(sql)-1] {
			if !strings.HasPrefix(strings.TrimSpace(statement), "SELECT") {
				t.Errorf("%s: a statement that is not a selection: %s", path, statement)
			}
		}
		if !strings.Contains(sql[1], "FROM reader_credential") || strings.Contains(strings.Join(sql, " "), " credential ") {
			t.Errorf("%s: the token is not looked up among the credentials of readers only: %q", path, sql)
		}
	}
	// A wrong token: one selection, and nothing more.
	seen.sql = nil
	if a := w.catalog("a2pr_wrong", catalogOfCapacities); a.status != 401 || len(seen.sql) != 3 {
		t.Errorf("a wrong token: %d, %q", a.status, seen.sql)
	}
	if after := w.everything(); after != before {
		t.Errorf("the calls of a reader wrote:\n%s\nbefore:\n%s", after, before)
	}
}

// Readers use two connections at once, whatever they ask: the others wait, and an agent does not. A
// page has the latest request of a Capacity and not those before, which only grow.
func TestCatalogLeavesTheDatabaseToTheAgents(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	w.want(w.change("alice", 2), 202, "")
	err := store.AsReader(t.Context(), w.server.catalog.database, token, func(_ *store.Reader, tx pgx.Tx) error {
		page, err := store.CatalogPage(t.Context(), tx, "", "", 10)
		if err == nil && (len(page) != 1 || len(page[0].Requests) != 1 || page[0].Latest().Action != capacity.Change) {
			t.Errorf("a page: %+v", page)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for range catalogTurns {
		w.server.catalog.turns <- struct{}{}
	}
	w.server.catalog.databaseLimit = 200 * time.Millisecond
	w.want(w.catalog(token, catalogOfCapacities), 503, "unavailable")
	w.want(w.get("alice", teamA), 200, "")
	<-w.server.catalog.turns
	for range 3 { // a call gives its turn back
		w.want(w.catalog(token, catalogOfCapacities), 200, "")
	}
}

// A Capacity whose resources and file are gone is not listed, though a change of it is still open.
func TestCatalogOfOneRemovedByHand(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	w.want(w.change("alice", 2), 202, "")
	w.byHand("", "success")
	w.kube.remove()
	w.observe()
	if phase := w.get("alice", teamA).phase(); !strings.HasPrefix(phase, "released") {
		t.Fatalf("the phase is %s", phase)
	}
	if a := w.catalog(token, catalogOfCapacities); len(w.page(a)) != 0 {
		t.Errorf("the catalog has %s", a.raw)
	}
}

// The catalog is answered from the registry alone, 200 times in a row, while GitLab and
// Kubernetes fail every call; after three minutes without an observation the phase is unknown.
func TestCatalogAsksNobody(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	w.follow()
	w.wantPhase("ready observed")
	// Its handlers have the database and nothing of a system that could be called: not even through
	// the modules, of which they have the three methods that make no call.
	if methods := reflect.TypeFor[spoken](); methods.NumMethod() != 3 || methods.Method(0).Name != "Connection" || methods.Method(1).Name != "Describe" || methods.Method(2).Name != "Engine" {
		t.Errorf("the catalog can ask the modules for more: %v", methods)
	}
	for i := range reflect.TypeFor[catalog]().NumField() {
		field := reflect.TypeFor[catalog]().Field(i)
		if !slices.Contains([]string{"*pgxpool.Pool", "time.Duration", "chan struct {}", "server.spoken"}, field.Type.String()) {
			t.Errorf("the catalog has %s, a %s", field.Name, field.Type)
		}
	}
	w.gitlab.set(func(*http.Request) int { return cut }, nil)
	w.kube.fail(500)
	gitlab, kube := w.gitlab.calls, w.kube.calls
	first := w.catalog(token, catalogOfCapacities)
	if w.page(first)[0]["phase"] != "ready" {
		t.Fatalf("the catalog: %s", first.raw)
	}
	start := time.Now()
	for range 100 {
		if a := w.catalog(token, catalogOfCapacities); a.raw != first.raw {
			t.Fatalf("got %s, before %s", a.raw, first.raw)
		}
		w.want(w.catalog(token, catalogOfKinds), 200, "")
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("200 reads took %v", took)
	}
	age := func(age string) { w.exec("UPDATE capacity SET observed_at = now() - $1::interval", age) }
	age("170 seconds")
	if e := w.entry(token, "namespace.team-a"); e["phase"] != "ready" || e["reason"] != "observed" {
		t.Errorf("after 170 seconds: %v", e)
	}
	age("190 seconds")
	e := w.entry(token, "namespace.team-a")
	if e["phase"] != "unknown" || e["reason"] != "observation_stale" || e["on_main"] != true || e["parameters"].(map[string]any)["pods"] != 5.0 {
		t.Errorf("after 190 seconds: %v", e)
	}
	if w.gitlab.calls != gitlab || w.kube.calls != kube {
		t.Errorf("the reads made %d calls to GitLab and %d to Kubernetes", w.gitlab.calls-gitlab, w.kube.calls-kube)
	}
	// Its owner is told the same.
	w.gitlab.set(nil, nil)
	w.kube.fail(0)
	w.sameAsOwner(token, "alice", "namespace.team-a")
}

// The two paths accept GET only, before the token is looked at, and every other path under
// /catalog/v1/ is 404, whatever the token. Nothing is recorded.
func TestCatalogMethodsAndPaths(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	before, gitlab, kube := w.everything(), w.gitlab.calls, w.kube.calls
	tokens := []string{token, "wrong", "", "token-alice"}
	for _, path := range []string{catalogOfCapacities, catalogOfKinds, catalogOfCapacities + "?limit=0"} {
		for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, "PROPFIND"} {
			for _, token := range tokens {
				r := catalogRequest(method, path, token)
				r.Header.Set("Content-Type", "application/json")
				a := send(w.server, r)
				if a.status != 405 || a.header.Get("Allow") != "GET" || a.code() != "method_not_allowed" || a.header.Get("WWW-Authenticate") != "" {
					t.Errorf("%s %s with the token %q: %d, Allow %q: %s", method, path, token, a.status, a.header.Get("Allow"), a.raw)
				}
			}
		}
	}
	for _, path := range []string{
		"/catalog/v1/", "/catalog/v1", "/catalog", "/catalog/", "/catalog/v2/capacities", "/catalog/v1/capacities/", "/catalog/v1/capacities/namespace.team-a",
		"/catalog/v1/capacities/namespace.team-a/release", "/catalog/v1/kinds/namespace", "/catalog/v1/readers", "/catalog/v1/agents",
		"/v1/catalog/capacities", "/v1/catalog/v1/capacities", "/v1/readers",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete} {
			for _, token := range tokens {
				if a := send(w.server, catalogRequest(method, path, token)); a.status != 404 || a.code() != "not_found" {
					t.Errorf("%s %s with the token %q: %d %s", method, path, token, a.status, a.raw)
				}
			}
		}
	}
	if after := w.everything(); after != before || w.gitlab.calls != gitlab || w.kube.calls != kube {
		t.Errorf("something was recorded or called:\n%s\nbefore:\n%s", after, before)
	}
}

// A reader's token is answered by the operations of agents like a token that does not exist,
// and an agent's token likewise by the catalog. The profile does not name the catalog.
func TestReadersAndAgentsAreApart(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	w.status("bob", store.Suspended)
	before, gitlab, kube := w.everything(), w.gitlab.calls, w.kube.calls
	as := func(token, method, path, body string) reply {
		r := requestOf("alice", method, path, body, key(9))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Request-Id", "same")
		return send(w.server, r)
	}
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, capacities, ""}, {http.MethodPost, capacities, with("other", small)}, {http.MethodPost, teamA + "/release", ""},
		{http.MethodGet, teamA, ""}, {http.MethodPut, teamA, bigger}, {http.MethodGet, teamA + "/history", ""}, {http.MethodGet, "/v1/kinds", ""},
	} {
		reader, unknown := as(token, tt.method, tt.path, tt.body), as("a2pr_"+strings.Repeat("0", 64), tt.method, tt.path, tt.body)
		if reader.status != 401 || reader.code() != "unauthorized" || reader.header.Get("WWW-Authenticate") != "Bearer" ||
			reader.raw != unknown.raw || !reflect.DeepEqual(reader.header, unknown.header) {
			t.Errorf("%s %s with the token of a reader: %d %s %v, and with one that does not exist: %d %s %v",
				tt.method, tt.path, reader.status, reader.raw, reader.header, unknown.status, unknown.raw, unknown.header)
		}
	}
	// An agent's token on the catalog, with its profile or without, active or suspended.
	unknown := w.catalog("a2p_"+strings.Repeat("0", 64), catalogOfCapacities)
	for _, path := range []string{catalogOfCapacities, catalogOfKinds} {
		for _, r := range []*http.Request{requestOf("alice", http.MethodGet, path, "", ""), catalogRequest(http.MethodGet, path, "token-alice"), catalogRequest(http.MethodGet, path, "token-bob")} {
			a := send(w.server, r)
			if a.status != 401 || a.code() != "unauthorized" || a.header.Get("WWW-Authenticate") != "Bearer" || a.raw != unknown.raw {
				t.Errorf("%s with the token of an agent: %d %s", path, a.status, a.raw)
			}
		}
	}
	basic := catalogRequest(http.MethodGet, catalogOfCapacities, "")
	basic.SetBasicAuth("backstage", token)
	w.want(send(w.server, basic), 401, "unauthorized")
	if after := w.everything(); after != before || w.gitlab.calls != gitlab || w.kube.calls != kube {
		t.Errorf("something was recorded or called:\n%s\nbefore:\n%s", after, before)
	}
	// The catalog needs no UCP-Agent, and ignores one.
	with := requestOf("alice", http.MethodGet, catalogOfCapacities, "", "")
	with.Header.Set("Authorization", "bearer "+token)
	if a := send(w.server, with); a.status != 200 || a.raw != w.catalog(token, catalogOfCapacities).raw || strings.Contains(a.raw, `"ucp"`) {
		t.Errorf("with the profile of another: %d %s", a.status, a.raw)
	}
	profile := send(w.server, httptest.NewRequest(http.MethodGet, "/.well-known/ucp", nil))
	if profile.status != 200 || strings.Contains(profile.raw, "catalog") || strings.Contains(profile.raw, "reader") {
		t.Errorf("the profile: %d %s", profile.status, profile.raw)
	}

	// A rotation with an overlap, then a revocation, which counts from the next call.
	second, err := store.RotateReaderToken(t.Context(), w.admin, "backstage", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w.want(w.catalog(token, catalogOfCapacities), 200, "")
	w.want(w.catalog(second, catalogOfKinds), 200, "")
	w.exec("UPDATE reader_credential SET expires_at = now() WHERE expires_at IS NOT NULL")
	w.want(w.catalog(token, catalogOfCapacities), 401, "unauthorized")
	w.want(w.catalog(second, catalogOfCapacities), 200, "")
	if err := store.RevokeReader(t.Context(), w.admin, "backstage"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{catalogOfCapacities, catalogOfKinds} {
		w.want(w.catalog(second, path), 401, "unauthorized")
	}
	if _, err := store.RotateReaderToken(t.Context(), w.admin, "backstage", 0); err == nil {
		t.Error("the token of a revoked reader was rotated")
	}
}

// A database that does not answer is 503 unavailable, without Retry-After, and 401 without a
// token; a method that is not GET is still 405.
func TestCatalogWithoutTheDatabase(t *testing.T) {
	w, database := newRelayedWorld(t)
	token := w.reader("backstage")
	w.want(w.create("alice", 1), 202, "")
	for name, silent := range map[string]bool{"stopped": false, "silent": true} {
		t.Run(name, func(t *testing.T) {
			w.server.catalog.databaseLimit = 10 * time.Second
			w.want(w.catalog(token, catalogOfCapacities), 200, "")
			database.stop()
			if silent {
				database.start(true)
				w.server.catalog.databaseLimit = 200 * time.Millisecond
			}
			gitlab, kube := w.gitlab.calls, w.kube.calls
			start := time.Now()
			for _, path := range []string{catalogOfCapacities, catalogOfKinds, catalogOfCapacities + "?limit=0"} {
				a := w.catalog(token, path)
				if a.status != 503 || a.code() != "unavailable" || len(a.body) != 2 || a.header.Get("Retry-After") != "" {
					t.Errorf("%s: %d %s, Retry-After %q", path, a.status, a.raw, a.header.Get("Retry-After"))
				}
				if a := w.catalog("", path); a.status != 401 || a.code() != "unauthorized" || a.header.Get("WWW-Authenticate") != "Bearer" {
					t.Errorf("%s without a token: %d %s", path, a.status, a.raw)
				}
				if a := send(w.server, catalogRequest(http.MethodPost, path, token)); a.status != 405 || a.header.Get("Allow") != "GET" {
					t.Errorf("POST %s: %d %s", path, a.status, a.raw)
				}
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("the answers took %v", took)
			}
			if w.gitlab.calls != gitlab || w.kube.calls != kube {
				t.Error("GitLab or Kubernetes was called")
			}
			if silent {
				database.stop()
			}
			database.start(false)
			w.server.catalog.databaseLimit = 10 * time.Second
			w.want(w.catalog(token, catalogOfCapacities), 200, "")
		})
	}
	if lines := w.logs.lines(t, "database"); len(lines) == 0 || lines[0]["level"] != "WARN" || strings.Contains(w.logs.String(), token) {
		t.Errorf("the log of a database that does not answer: %v", lines)
	}
}

// A query that PostgreSQL refuses is the server's failure: 500, and the log says why.
func TestCatalogQueryFails(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.want(w.create("alice", 1), 202, "")
	w.exec("REVOKE SELECT ON request FROM a2p_server")
	a := w.catalog(token, catalogOfCapacities)
	if a.status != 500 || a.code() != "internal_error" || len(a.body) != 2 || a.header.Get("Retry-After") != "" || strings.Contains(a.raw, "permission") {
		t.Errorf("%d %s", a.status, a.raw)
	}
	w.want(w.catalog(token, catalogOfKinds), 200, "") // it asks nothing of that table
	w.want(w.catalog("", catalogOfCapacities), 401, "unauthorized")
	lines := w.logs.lines(t, "database")
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || !strings.Contains(fmt.Sprint(lines[0]["error"]), "permission denied for table request") || lines[0]["request_id"] == nil {
		t.Errorf("the log: %v", lines)
	}
	w.exec("GRANT SELECT ON request TO a2p_server")
	w.want(w.catalog(token, catalogOfCapacities), 200, "")
	// So is the table of readers that cannot be read.
	w.exec("REVOKE SELECT ON reader_credential FROM a2p_server")
	for _, path := range []string{catalogOfCapacities, catalogOfKinds} {
		w.want(w.catalog(token, path), 500, "internal_error")
	}
}

// The request log names the reader, and not an agent; no line has a token.
func TestCatalogLog(t *testing.T) {
	w := newWorld(t)
	token := w.reader("backstage")
	w.want(w.create("alice", 1), 202, "")
	r := catalogRequest(http.MethodGet, catalogOfCapacities+"?limit=5", token)
	r.Header.Set("Request-Id", "from-backstage")
	if a := send(w.server, r); a.status != 200 || a.header.Get("Request-Id") != "from-backstage" {
		t.Fatalf("%d %v", a.status, a.header)
	}
	w.want(w.catalog(token, catalogOfKinds), 200, "")
	w.want(w.catalog("wrong", catalogOfCapacities), 401, "unauthorized")
	w.want(w.catalog("token-alice", catalogOfCapacities), 401, "unauthorized")
	w.want(send(w.server, catalogRequest(http.MethodPost, catalogOfCapacities, token)), 405, "method_not_allowed")
	w.want(w.catalog(token, "/catalog/v1/other"), 404, "not_found")
	w.want(w.catalog(token, catalogOfCapacities+"?limit=0"), 400, "invalid_request")
	lines := w.logs.lines(t, "request")
	want := []string{
		"POST /v1/capacities 202 agent=alice", // the creation: the calls of agents are as before
		"GET /catalog/v1/capacities 200 reader=backstage", "GET /catalog/v1/kinds 200 reader=backstage",
		"GET /catalog/v1/capacities 401 reader=", "GET /catalog/v1/capacities 401 reader=",
		"POST /catalog/v1/capacities 405 reader=", "GET / 404 reader=", "GET /catalog/v1/capacities 400 reader=backstage",
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines: %v", len(lines), lines)
	}
	for i, line := range lines {
		who := "agent"
		if _, has := line["reader"]; has {
			who = "reader"
		}
		_, agent := line["agent"]
		_, reader := line["reader"]
		if got := fmt.Sprintf("%v %v %v %s=%v", line["method"], line["route"], line["status"], who, line[who]); got != want[i] || agent == reader ||
			line["time"] == nil || line["level"] != "INFO" || line["request_id"] == nil || line["duration_ms"] == nil {
			t.Errorf("line %d is %v, want %s", i, line, want[i])
		}
	}
	if lines[1]["request_id"] != "from-backstage" {
		t.Errorf("the id of the request: %v", lines[1])
	}
	for _, secret := range []string{token, strings.TrimPrefix(token, "a2pr_"), digestOf(token), "token-alice", "Bearer"} {
		if strings.Contains(w.logs.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
}

// A reader was created, used and rotated: no table, log or answer has a token, and only the
// credential of each has its digest.
func TestCatalogSearchAfterUse(t *testing.T) {
	w := newWorld(t)
	first := w.reader("backstage")
	w.ready()
	var answers strings.Builder
	use := func(token string, status int) {
		t.Helper()
		for _, path := range []string{catalogOfCapacities, catalogOfKinds, catalogOfCapacities + "?limit=0", "/catalog/v1/other", teamA} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				a := send(w.server, catalogRequest(method, path, token))
				answers.WriteString(a.raw + fmt.Sprint(a.header))
				if path == catalogOfKinds && method == http.MethodGet && a.status != status {
					t.Errorf("%d, want %d: %s", a.status, status, a.raw)
				}
			}
		}
	}
	use(first, 200)
	second, err := store.RotateReaderToken(t.Context(), w.admin, "backstage", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	use(first, 200)
	use(second, 200)
	third, err := store.RotateReaderToken(t.Context(), w.admin, "backstage", 0)
	if err != nil {
		t.Fatal(err)
	}
	use(second, 401)
	use(third, 200)
	w.server.catalog.database.Close() // its errors are logged too
	use(third, 503)
	rows := w.everything()
	for _, token := range []string{first, second, third} {
		secret := strings.TrimPrefix(token, "a2pr_")
		for name, text := range map[string]string{"answer": answers.String(), "log": w.logs.String(), "table": rows} {
			if strings.Contains(text, secret) || name != "table" && strings.Contains(text, digestOf(token)) {
				t.Errorf("a %s has a token or its digest", name)
			}
		}
		if n := strings.Count(rows, digestOf(token)); n != 1 {
			t.Errorf("the digest of a token is in the tables %d times, want once", n)
		}
	}
}

// TestCatalogSamples writes one real answer of each kind for scripts/ucp_test.sh, which checks
// them against docs/catalog/v1/catalog.json: files named <schema>__<name>.json.
func TestCatalogSamples(t *testing.T) {
	dir := os.Getenv("A2P_CATALOG_SAMPLES")
	if dir == "" {
		t.Skip("A2P_CATALOG_SAMPLES is not set: run scripts/ucp_test.sh")
	}
	keep := func(schema, name string, a reply) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, schema+"__"+name+".json"), []byte(a.raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	failure := func(w *world, a reply, status int, code string) {
		t.Helper()
		w.want(a, status, code)
		keep("error", fmt.Sprint(status, "-", code), a)
	}
	// An attachment, what it names, and what nobody has looked at yet.
	w := newAttachmentWorld(t)
	token := w.reader("backstage")
	keep("kinds_answer", "all", w.catalog(token, catalogOfKinds))
	w.mergedAttachment()
	w.observe()
	keep("capacities_answer", "attachment-merged", w.catalog(token, catalogOfCapacities))
	w.attached(attached{phase: "Succeeded"})
	w.attachment("ready observed")
	keep("capacities_answer", "attachment-ready", w.catalog(token, catalogOfCapacities))
	keep("capacities_answer", "page", w.catalog(token, catalogOfCapacities+"?limit=2"))
	keep("capacities_answer", "last-page", w.catalog(token, catalogOfCapacities+"?limit=2&after="+base64.RawURLEncoding.EncodeToString([]byte("redis.orders"))))
	w.exec("UPDATE capacity SET observed_at = now() - interval '4 minutes'")
	keep("capacities_answer", "stale", w.catalog(token, catalogOfCapacities))
	failure(w, w.catalog(token, catalogOfCapacities+"?limit=501"), 400, "invalid_request")
	failure(w, w.catalog("token-alice", catalogOfCapacities), 401, "unauthorized")
	failure(w, w.catalog(token, "/catalog/v1/capacities/attachment.x"), 404, "not_found")
	failure(w, send(w.server, catalogRequest(http.MethodDelete, catalogOfCapacities, token)), 405, "method_not_allowed")
	w.exec("REVOKE SELECT ON request FROM a2p_server")
	failure(w, w.catalog(token, catalogOfCapacities), 500, "internal_error")

	// The namespaces of two agents, one before its merge request, and the other kinds.
	w, database := newRelayedWorld(t)
	token = w.reader("backstage")
	keep("capacities_answer", "none", w.catalog(token, catalogOfCapacities))
	w.ready()
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.send("bob", http.MethodPost, capacities, with("his", small), 2), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	keep("capacities_answer", "namespaces", w.catalog(token, catalogOfCapacities))
	database.stop()
	failure(w, w.catalog(token, catalogOfCapacities), 503, "unavailable")

	w = newGroupWorld(t)
	token = w.reader("backstage")
	w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
	keep("capacities_answer", "gitlab-group", w.catalog(token, catalogOfCapacities))
	for _, tt := range services {
		s := newServiceWorld(t, tt.kind)
		token = s.reader("backstage")
		s.ready()
		keep("capacities_answer", tt.kind, s.catalog(token, catalogOfCapacities))
	}
}
