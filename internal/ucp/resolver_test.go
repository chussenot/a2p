package ucp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentProfile(t *testing.T) {
	const address = "https://agent.example/profile.json"
	tests := []struct {
		name   string
		header []string
		want   string // empty: 400 invalid_profile_url
	}{
		{"profile", []string{`profile="` + address + `"`}, address},
		{"other members", []string{`a, b=1;x, c=(1 "two" three);q=0.5, d=?0, e=:aGk=:, f=1.25, profile="` + address + `";v=1 ,	g=tok/en`}, address},
		{"two header lines", []string{`a=1`, `profile="` + address + `"`}, address},
		{"last one wins", []string{`profile="https://other.example/", profile="` + address + `"`}, address},
		{"escapes", []string{`profile="https://agent.example/\"\\"`}, `https://agent.example/"\`},
		{"comma in the string", []string{`profile="https://agent.example/a,b"`}, `https://agent.example/a,b`},

		{"missing", nil, ""},
		{"empty", []string{""}, ""},
		{"no member profile", []string{`agent="` + address + `"`}, ""},
		{"no quotes", []string{`profile=` + address}, ""},
		{"token", []string{`profile=agent`}, ""},
		{"last one is not a string", []string{`profile="` + address + `", profile=1`}, ""},
		{"boolean", []string{`profile`}, ""},
		{"empty string", []string{`profile=""`}, ""},
		{"bare address", []string{address}, ""},
		{"unterminated", []string{`profile="` + address}, ""},
		{"bad escape", []string{`profile="https://agent.example/\a"`}, ""},
		{"not ASCII", []string{`profile="https://agent.example/é"`}, ""},
		{"trailing comma", []string{`profile="` + address + `",`}, ""},
		{"no comma", []string{`profile="` + address + `" a=1`}, ""},
		{"upper-case key", []string{`Profile="` + address + `"`}, ""},
		{"malformed after the profile", []string{`profile="` + address + `", b=1.2345`}, ""},

		{"http", []string{`profile="http://agent.example/"`}, ""},
		{"no host", []string{`profile="https:///profile.json"`}, ""},
		{"relative", []string{`profile="/profile.json"`}, ""},
		{"credentials", []string{`profile="https://user:pass@agent.example/"`}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AgentProfile(http.Header{"Ucp-Agent": tt.header})
			if tt.want == "" {
				wantError(t, err, http.StatusBadRequest, "invalid_profile_url")
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func wantError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Status != status || e.Code != code || e.Content == "" {
		t.Errorf("error %#v, want %d %s", err, status, code)
	}
}

const (
	capacity = `"io.github.chussenot.platform.capacity":[{"version":"2026-12-24","spec":"https://a.example/","schema":"https://a.example/s"}]`
	// both declares the two versions the server has, the later one first, and one it does not have.
	both = `"io.github.chussenot.platform.capacity":[{"version":"2026-12-25","spec":"https://a.example/","schema":"https://a.example/s"},` +
		`{"version":"2027-06-01","spec":"https://a.example/","schema":"https://a.example/s"},` +
		`{"version":"2026-12-24","spec":"https://a.example/","schema":"https://a.example/s"}]`
	checkout = `"dev.ucp.shopping.checkout":[{"version":"2026-08-25","spec":"https://a.example/","schema":"https://a.example/s"}]`
)

func platformProfile(capabilities string) string {
	return `{"ucp":{"version":"2026-08-25","services":{},"payment_handlers":{},"capabilities":{` + capabilities + `}}}`
}

// agent is a TLS server that counts its requests, and a resolver that trusts it.
func agent(t *testing.T, handler http.HandlerFunc) (*Resolver, string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	r := NewResolver(true)
	r.client.Transport.(*http.Transport).TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
	return r, server.URL, &hits
}

func TestNegotiate(t *testing.T) {
	service := func(fields string) string {
		return `{"ucp":{"version":"2026-08-25","payment_handlers":{},"services":{"com.example":[{` + fields + `}]},"capabilities":{` + capacity + `}}}`
	}
	tests := []struct {
		name, body string
		status     int    // 0: no error; 200: incompatible
		code       string // of an error, or the version that is negotiated
	}{
		{"common capability", platformProfile(capacity), 0, "2026-12-24"},
		{"among others", platformProfile(checkout + "," + capacity), 0, "2026-12-24"},
		{"several versions", platformProfile(strings.Replace(capacity, "[", `[{"version":"2027-06-01","spec":"s","schema":"s"},`, 1)), 0, "2026-12-24"},
		{"rest service", service(`"version":"2026-08-25","transport":"rest","spec":"s","schema":"s"`), 0, "2026-12-24"},
		{"a2a service without schema", service(`"version":"2026-08-25","transport":"a2a","spec":"s"`), 0, "2026-12-24"},
		{"the later version only", platformProfile(strings.Replace(capacity, "2026-12-24", "2026-12-25", 1)), 0, "2026-12-25"},
		{"the two former versions, the latest of them", platformProfile(both), 0, "2026-12-25"},
		{"every version, the latest that the server has", platformProfile(strings.Replace(both, "[", `[{"version":"2027-01-01","spec":"s","schema":"s"},`, 1)), 0, "2027-01-01"},

		{"only a checkout", platformProfile(checkout), 200, ""},
		{"a version the server does not have", platformProfile(strings.Replace(capacity, "2026-12-24", "2027-06-01", 1)), 200, ""},
		{"no capabilities", `{"ucp":{"version":"2026-08-25","services":{},"payment_handlers":{}}}`, 200, ""},

		{"older protocol", strings.Replace(platformProfile(capacity), "2026-08-25", "2026-04-08", 1), 422, "version_unsupported"},
		{"older protocol with another shape", `{"ucp":{"version":"2026-04-08"}}`, 422, "version_unsupported"},

		{"not JSON", `<html>`, 422, "profile_malformed"},
		{"empty", ``, 422, "profile_malformed"},
		{"an array", `[]`, 422, "profile_malformed"},
		{"null", `null`, 422, "profile_malformed"},
		{"two documents", platformProfile(capacity) + `{}`, 422, "profile_malformed"},
		{"no ucp", `{}`, 422, "profile_malformed"},
		{"ucp in capitals", strings.Replace(platformProfile(capacity), "ucp", "UCP", 1), 422, "profile_malformed"},
		{"version that is not a date", `{"ucp":{"version":"draft","services":{},"payment_handlers":{}}}`, 422, "profile_malformed"},
		{"no services", `{"ucp":{"version":"2026-08-25","payment_handlers":{}}}`, 422, "profile_malformed"},
		{"no payment handlers", `{"ucp":{"version":"2026-08-25","services":{}}}`, 422, "profile_malformed"},
		{"capabilities null", `{"ucp":{"version":"2026-08-25","services":{},"payment_handlers":{},"capabilities":null}}`, 422, "profile_malformed"},
		{"capability not in an array", platformProfile(`"com.example.a":{"version":"2026-08-25"}`), 422, "profile_malformed"},
		{"capability without schema", platformProfile(`"com.example.a":[{"version":"2026-08-25","spec":"s"}],` + capacity), 422, "profile_malformed"},
		{"capability without spec", platformProfile(`"com.example.a":[{"version":"2026-08-25","schema":"s"}],` + capacity), 422, "profile_malformed"},
		{"capability without version", platformProfile(`"com.example.a":[{"spec":"s","schema":"s"}],` + capacity), 422, "profile_malformed"},
		{"service without transport", service(`"version":"2026-08-25","spec":"s","schema":"s"`), 422, "profile_malformed"},
		{"service without spec", service(`"version":"2026-08-25","transport":"a2a"`), 422, "profile_malformed"},
		{"rest service without schema", service(`"version":"2026-08-25","transport":"rest","spec":"s"`), 422, "profile_malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, url, _ := agent(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tt.body)) })
			version, err := r.Negotiate(t.Context(), url)
			switch tt.status {
			case 0:
				if err != nil || version != tt.code {
					t.Errorf("version %q, error %v, want %s", version, err, tt.code)
				}
			case 200:
				if !errors.Is(err, ErrIncompatible) || version != "" {
					t.Errorf("version %q, error %v, want ErrIncompatible", version, err)
				}
			default:
				wantError(t, err, tt.status, tt.code)
			}
		})
	}

	// The message names both versions.
	_, err := negotiate([]byte(`{"ucp":{"version":"2026-04-08"}}`))
	if !strings.Contains(err.Error(), "2026-04-08") || !strings.Contains(err.Error(), Version) {
		t.Errorf("version_unsupported does not name the versions: %v", err)
	}
}

func TestProfileUnreachable(t *testing.T) {
	good := platformProfile(capacity)
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, good, http.StatusInternalServerError) }},
		{"not found", http.NotFound},
		{"redirect to a good profile", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/good" {
				_, _ = w.Write([]byte(good))
				return
			}
			http.Redirect(w, r, "/good", http.StatusFound)
		}},
		{"too large", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(good + strings.Repeat(" ", maxProfile)))
		}},
		{"cut off", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write([]byte(good))
		}},
		{"silent", func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			panic(http.ErrAbortHandler) // to return would answer 200, which can still arrive
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, url, hits := agent(t, tt.handler)
			if tt.name == "silent" {
				r.client.Timeout = time.Second // enough for the handshake on a busy machine
			}
			_, err := r.Negotiate(t.Context(), url)
			wantError(t, err, http.StatusFailedDependency, "profile_unreachable")
			if hits.Load() != 1 {
				t.Errorf("%d requests, want 1", hits.Load())
			}
		})
	}

	t.Run("host down", func(t *testing.T) {
		server := httptest.NewTLSServer(http.NotFoundHandler())
		server.Close()
		_, err := NewResolver(true).Negotiate(t.Context(), server.URL)
		wantError(t, err, http.StatusFailedDependency, "profile_unreachable")
	})
	t.Run("certificate not trusted", func(t *testing.T) {
		_, url, hits := agent(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(good)) })
		_, err := NewResolver(true).Negotiate(t.Context(), url)
		wantError(t, err, http.StatusFailedDependency, "profile_unreachable")
		if hits.Load() != 0 {
			t.Error("the profile was requested")
		}
	})
	t.Run("host does not resolve", func(t *testing.T) {
		_, err := NewResolver(true).Negotiate(t.Context(), "https://agent.invalid/")
		wantError(t, err, http.StatusBadRequest, "invalid_profile_url")
	})
}

func TestSpecialUseAddress(t *testing.T) {
	r, url, hits := agent(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(platformProfile(capacity))) })
	strict := NewResolver(false)
	strict.client.Transport.(*http.Transport).TLSClientConfig = r.client.Transport.(*http.Transport).TLSClientConfig
	port := url[strings.LastIndex(url, ":"):]
	for _, address := range []string{url, "https://localhost" + port, "https://[::ffff:127.0.0.1]" + port} {
		_, err := strict.Negotiate(t.Context(), address)
		wantError(t, err, http.StatusFailedDependency, "profile_unreachable")
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests to loopback, want none", hits.Load())
	}
	if _, err := r.Negotiate(t.Context(), url); err != nil {
		t.Errorf("loopback allowed: %v", err)
	}

	// Refused before the connection, even by a server on loopback.
	for _, address := range []string{"https://169.254.169.254/", "https://10.0.0.1/"} {
		_, err := r.Negotiate(t.Context(), address)
		wantError(t, err, http.StatusFailedDependency, "profile_unreachable")
		if err == nil || !strings.Contains(err.Error(), "special-use") {
			t.Errorf("%s: %v, want a refusal of the address", address, err)
		}
	}
	// A network of the configuration, and nothing beside it.
	listed := NewResolver(false, netip.MustParsePrefix("127.0.0.0/31"))
	listed.client.Transport.(*http.Transport).TLSClientConfig = r.client.Transport.(*http.Transport).TLSClientConfig
	if _, err := listed.Negotiate(t.Context(), url); err != nil {
		t.Errorf("an address in a network of the configuration: %v", err)
	}
	for _, address := range []string{"https://127.0.0.2" + port, "https://10.0.0.1/"} {
		if _, err := listed.Negotiate(t.Context(), address); err == nil || !strings.Contains(err.Error(), "special-use") {
			t.Errorf("%s, in no network of the configuration: %v", address, err)
		}
	}
	if r.client.Transport.(*http.Transport).Proxy != nil {
		t.Error("the resolver uses a proxy, whose address would be checked instead of the profile's")
	}
}

func TestPublic(t *testing.T) {
	for ip, want := range map[string]bool{
		"1.1.1.1": true, "172.15.0.1": true, "100.63.0.1": true, "223.255.255.255": true, "2606:4700::1111": true, "2001:4860:4860::8888": true,
		"0.0.0.0": false, "10.0.0.1": false, "100.64.0.1": false, "127.0.0.1": false, "169.254.169.254": false,
		"172.31.0.1": false, "192.168.1.1": false, "198.19.0.1": false, "203.0.113.1": false, "224.0.0.1": false, "255.255.255.255": false,
		"::": false, "::1": false, "64:ff9b::a00:1": false, "fc00::1": false, "fe80::1": false, "fe80::1%eth0": false,
		"ff02::1": false, "2001:db8::1": false, "2002:a00:1::": false,
	} {
		if got := public(netip.MustParseAddr(ip)); got != want {
			t.Errorf("public(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestProfileCache(t *testing.T) {
	tests := []struct {
		name, cacheControl string
		status             int
		want               time.Duration
	}{
		{"max-age", "public, max-age=300", 200, 5 * time.Minute},
		{"quoted, in capitals", `Max-Age="300"`, 200, 5 * time.Minute},
		{"at least a minute", "max-age=1", 200, time.Minute},
		{"at most an hour", "max-age=86400", 200, time.Hour},
		{"none", "", 200, time.Minute},
		{"not a number", "max-age=soon", 200, time.Minute},
		{"no-store", "no-store", 200, time.Minute},
		{"failure", "max-age=300", 500, 10 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, url, hits := agent(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Cache-Control", tt.cacheControl)
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(platformProfile(capacity)))
			})
			start := time.Now()
			for _, step := range []struct {
				at   time.Duration
				want int32
			}{{0, 1}, {tt.want - time.Second, 1}, {tt.want, 2}} {
				r.now = func() time.Time { return start.Add(step.at) }
				if _, err := r.Negotiate(t.Context(), url); (err == nil) != (tt.status == 200) {
					t.Fatal(err)
				}
				if hits.Load() != step.want {
					t.Fatalf("after %v: %d requests, want %d", step.at, hits.Load(), step.want)
				}
			}
		})
	}
}

func TestConcurrentRequestsFetchOnce(t *testing.T) {
	r, url, hits := agent(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(platformProfile(capacity)))
	})
	// A client that goes away does not make the fetch fail for the others.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if version, err := r.Negotiate(gone, url); err != nil || version != "2026-12-24" {
				t.Error(version, err)
			}
		})
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Errorf("%d fetches, want 1", hits.Load())
	}
}

// A profile that gains a version is answered in the former one for as long as it is cached,
// an hour at most, while a server that reads it now negotiates the later one.
func TestProfileChangedAMomentAgo(t *testing.T) {
	var body atomic.Pointer[string]
	former, later := platformProfile(capacity), platformProfile(both)
	body.Store(&former)
	cached, url, _ := agent(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "max-age=86400")
		_, _ = w.Write([]byte(*body.Load()))
	})
	other := NewResolver(true)
	other.client.Transport = cached.client.Transport
	start := time.Now()
	negotiated := func(r *Resolver, after time.Duration) string {
		t.Helper()
		r.now = func() time.Time { return start.Add(after) }
		version, err := r.Negotiate(t.Context(), url)
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	if got := negotiated(cached, 0); got != "2026-12-24" {
		t.Fatalf("negotiated %s", got)
	}
	body.Store(&later)
	if a, b := negotiated(cached, time.Hour-time.Second), negotiated(other, time.Hour-time.Second); a != "2026-12-24" || b != "2026-12-25" {
		t.Errorf("the server that cached it negotiated %s and the other %s", a, b)
	}
	if got := negotiated(cached, time.Hour); got != "2026-12-25" {
		t.Errorf("after an hour: %s", got)
	}
}
