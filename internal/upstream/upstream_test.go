package upstream

import (
	"errors"
	"net/http"
	"net/url"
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
