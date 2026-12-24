package ucp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const publicURL = "https://127.0.0.1:8443"

func getProfile(method string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/.well-known/ucp", nil)
	req.Header = header
	w := httptest.NewRecorder()
	ProfileHandler(publicURL).ServeHTTP(w, req)
	return w
}

// That the profile is valid against the official schema: scripts/ucp_test.sh.
func TestProfile(t *testing.T) {
	w := getProfile(http.MethodGet, http.Header{})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q", w.Code, w.Header().Get("Content-Type"))
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// The whole document: nothing else is claimed.
	want := `{"ucp":{` +
		`"capabilities":{"io.github.chussenot.platform.capacity":[{` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-24/capacity.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","version":"2026-12-24"}]},` +
		`"payment_handlers":{},` +
		`"services":{"io.github.chussenot.platform":[{"endpoint":"https://127.0.0.1:8443/v1",` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-24/rest.openapi.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","transport":"rest","version":"2026-12-24"}]},` +
		`"version":"2026-08-25"}}`
	if w.Body.String() != want {
		t.Errorf("profile:\n%s\nwant:\n%s", w.Body, want)
	}
}

func TestProfileCaching(t *testing.T) {
	first := getProfile(http.MethodGet, http.Header{})
	etag := first.Header().Get("ETag")
	if etag == "" || first.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("headers: %v", first.Header())
	}
	tests := []struct {
		name, method, ifNoneMatch string
		wantCode                  int
		wantBody                  bool
	}{
		{"same ETag", http.MethodGet, etag, http.StatusNotModified, false},
		{"one of several", http.MethodGet, `"other", ` + etag, http.StatusNotModified, false},
		{"another ETag", http.MethodGet, `"other"`, http.StatusOK, true},
		{"HEAD", http.MethodHead, "", http.StatusOK, false},
		{"POST", http.MethodPost, "", http.StatusMethodNotAllowed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := getProfile(tt.method, http.Header{"If-None-Match": {tt.ifNoneMatch}})
			if w.Code != tt.wantCode || (w.Body.Len() > 0) != tt.wantBody {
				t.Errorf("status %d with %d bytes, want %d", w.Code, w.Body.Len(), tt.wantCode)
			}
			if w.Code == http.StatusNotModified && w.Header().Get("ETag") != etag {
				t.Errorf("304 with the ETag %q, want %q", w.Header().Get("ETag"), etag)
			}
			if w.Code == http.StatusMethodNotAllowed && w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("Allow = %q", w.Header().Get("Allow"))
			}
		})
	}
}

func TestEnvelopes(t *testing.T) {
	const negotiated = `{"io.github.chussenot.platform.capacity":[{"version":"2026-12-24"}]}`
	for _, tt := range []struct {
		name                 string
		envelope             Envelope
		status, capabilities string
	}{
		{"success", Success(), "success", negotiated},
		{"failure", Failure(), "error", negotiated},
		{"incompatible", IncompatibleEnvelope(), "error", `{}`},
	} {
		got, err := json.Marshal(tt.envelope)
		want := `{"version":"2026-08-25","status":"` + tt.status + `","capabilities":` + tt.capabilities + `}`
		if err != nil || string(got) != want {
			t.Errorf("%s: %s, %v, want %s", tt.name, got, err, want)
		}
	}
}

// TestSamples writes real answers for scripts/ucp_test.sh, which validates them.
func TestSamples(t *testing.T) {
	dir := os.Getenv("A2P_SAMPLES")
	if dir == "" {
		t.Skip("A2P_SAMPLES is not set: run scripts/ucp_test.sh")
	}
	write := func(name string, body []byte) {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	marshal := func(name string, v any) {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		write(name, body)
	}

	write("profile__business", getProfile(http.MethodGet, http.Header{}).Body.Bytes())
	write("error__method", getProfile(http.MethodPost, http.Header{}).Body.Bytes())
	_, err := AgentProfile(http.Header{})
	marshal("error__header", err)
	marshal("error__malformed", negotiate([]byte(`[]`)))
	marshal("error__version", negotiate([]byte(`{"ucp":{"version":"2026-04-08"}}`)))
	marshal("ucp_success__negotiated", Success())
	marshal("ucp_error__negotiated", Failure())
	incompatible := map[string]any{
		"ucp": IncompatibleEnvelope(),
		"messages": []Message{{
			Type: "error", Code: "capabilities_incompatible", Content: "No common capability.", Severity: "unrecoverable",
		}},
	}
	marshal("ucp-error__incompatible", incompatible)
	marshal("outcome__incompatible", incompatible)
}
