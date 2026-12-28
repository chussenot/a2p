package upstream

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A proxy or a redirect would take the token elsewhere.
func TestHTTPClient(t *testing.T) {
	c := HTTPClient(time.Second, &http.Transport{Proxy: http.ProxyURL(&url.URL{Host: "proxy.example"})})
	if c.Transport.(*http.Transport).Proxy != nil {
		t.Error("the client uses a proxy")
	}
	if err := c.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Error("the client follows redirects")
	}
	if c.Timeout != time.Second {
		t.Errorf("timeout %v", c.Timeout)
	}
}

// A connection can lead to somebody else: after GitLab's pod was replaced, one went to its former
// address, and whoever answered there refused every call for as long as it was kept.
func TestAFailureEndsKeptConnections(t *testing.T) {
	for status, fresh := range map[int]bool{200: false, 404: false, 403: true, 502: true} {
		var peers []string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peers = append(peers, r.RemoteAddr)
			w.WriteHeader(status)
			_, _ = w.Write([]byte("{}"))
		}))
		token := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(token, []byte("t"), 0o600); err != nil {
			t.Fatal(err)
		}
		c := &Client{URL: s.URL, TokenFile: token, Header: "PRIVATE-TOKEN", HTTP: HTTPClient(time.Second, &http.Transport{})}
		for range 2 {
			_, _, _ = c.Get(t.Context(), "/x", nil)
		}
		s.Close()
		if len(peers) != 2 || (peers[0] != peers[1]) != fresh {
			t.Errorf("after a %d, the connections were %v; a new one: %v", status, peers, fresh)
		}
	}
}
