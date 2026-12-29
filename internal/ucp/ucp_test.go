package ucp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	// The whole document: nothing else is claimed. Each version names the schemas of its own
	// directory; all name one page and one endpoint.
	want := `{"ucp":{` +
		`"capabilities":{"io.github.chussenot.platform.capacity":[{` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-24/capacity.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","version":"2026-12-24"},{` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-25/capacity.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","version":"2026-12-25"},{` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2027-01-01/capacity.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","version":"2027-01-01"}]},` +
		`"payment_handlers":{},` +
		`"services":{"io.github.chussenot.platform":[{"endpoint":"https://127.0.0.1:8443/v1",` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-24/rest.openapi.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","transport":"rest","version":"2026-12-24"},` +
		`{"endpoint":"https://127.0.0.1:8443/v1",` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2026-12-25/rest.openapi.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","transport":"rest","version":"2026-12-25"},` +
		`{"endpoint":"https://127.0.0.1:8443/v1",` +
		`"schema":"https://chussenot.github.io/a2p/ucp/2027-01-01/rest.openapi.json",` +
		`"spec":"https://chussenot.github.io/a2p/reference/capacity-api/","transport":"rest","version":"2027-01-01"}]},` +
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
	for _, version := range Versions {
		negotiated := `{"io.github.chussenot.platform.capacity":[{"version":"` + version + `"}]}`
		for _, tt := range []struct {
			name                 string
			envelope             Envelope
			status, capabilities string
		}{
			{"success", Success(version), "success", negotiated},
			{"failure", Failure(version), "error", negotiated},
			{"incompatible", IncompatibleEnvelope(), "error", `{}`},
		} {
			got, err := json.Marshal(tt.envelope)
			want := `{"version":"2026-08-25","status":"` + tt.status + `","capabilities":` + tt.capabilities + `}`
			if err != nil || string(got) != want {
				t.Errorf("%s: %s, %v, want %s", tt.name, got, err, want)
			}
		}
	}
}

// The versions are compared as text, so they stay dates, the oldest first.
func TestVersions(t *testing.T) {
	if !slices.IsSorted(Versions) || len(slices.Compact(slices.Clone(Versions))) != len(Versions) {
		t.Errorf("versions %v", Versions)
	}
	for _, version := range Versions {
		if !isDate(version) {
			t.Errorf("%s is not a date", version)
		}
	}
}

// A code that came with a version is not one of a former version; the first codes are of all.
func TestHasOutcome(t *testing.T) {
	for _, tt := range []struct {
		version, code string
		want          bool
	}{
		{"2026-12-24", "not_found", true},
		{"2026-12-25", "not_found", true},
		{"2026-12-24", "in_use", false},
		{"2026-12-25", "in_use", true},
		{"2027-01-01", "in_use", true},
	} {
		if got := HasOutcome(tt.version, tt.code); got != tt.want {
			t.Errorf("%s in %s: %v", tt.code, tt.version, got)
		}
	}
}

// The files of a version never change once it was released: a client may have them. These are
// the digests of the commits that released them. A digest is never updated: what is new goes into a new
// version.
func TestFormerVersionUntouched(t *testing.T) {
	released := map[string]map[string]string{
		"2026-12-24": {
			"capacity.json":     "57ba8b0791df4e81c690da73bfef9fbd7b2bdbf3d4cf26dedf8030b34efdbf6c",
			"rest.openapi.json": "01117d01af79d13b472d9d01076c9027beb2b4ba9cb0853227a22d0513933649",
		},
		"2026-12-25": {
			"capacity.json":     "4fe05d834e02d411acf0892ee733e7c36ff15e724605692bcdcd0143656154f7",
			"rest.openapi.json": "a34b2f7ab8f36a868085cd3035f0a1c0fce5b0c4d49582952844685c234bf4d1",
		},
	}
	for version, files := range released {
		dir := filepath.Join("..", "..", "docs", "ucp", version)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != len(files) {
			t.Errorf("%s has %d files, want %d", dir, len(entries), len(files))
		}
		for name, want := range files {
			content, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(content)
			if got := hex.EncodeToString(sum[:]); got != want {
				t.Errorf("%s/%s changed: its digest is %s, and was %s when the version was released", version, name, got, want)
			}
		}
	}
	// Every version the server has is published, with the two files the profile declares.
	for _, version := range Versions {
		for _, name := range []string{"capacity.json", "rest.openapi.json"} {
			if _, err := os.Stat(filepath.Join("..", "..", "docs", "ucp", version, name)); err != nil {
				t.Error(err)
			}
		}
	}
}

// TestSamples writes real answers for scripts/ucp_test.sh, which validates them: once per
// version, into the directory of that version.
func TestSamples(t *testing.T) {
	root := os.Getenv("A2P_SAMPLES")
	if root == "" {
		t.Skip("A2P_SAMPLES is not set: run scripts/ucp_test.sh")
	}
	for _, version := range Versions {
		dir := filepath.Join(root, version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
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
		_, err = negotiate([]byte(`[]`))
		marshal("error__malformed", err)
		_, err = negotiate([]byte(`{"ucp":{"version":"2026-04-08"}}`))
		marshal("error__version", err)
		marshal("ucp_success__negotiated", Success(version))
		marshal("ucp_error__negotiated", Failure(version))
		incompatible := map[string]any{
			"ucp": IncompatibleEnvelope(),
			"messages": []Message{{
				Type: "error", Code: "capabilities_incompatible", Content: "No common capability.", Severity: "unrecoverable",
			}},
		}
		marshal("ucp-error__incompatible", incompatible)
		marshal("outcome__incompatible", incompatible)
	}
}
