package kube

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

func TestGet(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/here":
			fmt.Fprint(w, `{"metadata":{"name":"here"}}`)
		case "/api/v1/namespaces/refused":
			w.WriteHeader(http.StatusForbidden)
		case "/api/v1/namespaces/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	ca, token := filepath.Join(dir, "ca"), filepath.Join(dir, "token")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := errors.Join(os.WriteFile(ca, block, 0o600), os.WriteFile(token, []byte("secret"), 0o600)); err != nil {
		t.Fatal(err)
	}
	c, err := New("", server.URL, ca, token)
	if err != nil {
		t.Fatal(err)
	}
	var object struct{ Metadata struct{ Name string } }
	if ok, err := c.Get(context.Background(), "/api/v1/namespaces/here", &object); !ok || err != nil || object.Metadata.Name != "here" {
		t.Errorf("here: %v, %v, %+v", ok, err, object)
	}
	if ok, err := c.Get(context.Background(), "/api/v1/namespaces/absent", &object); ok || err != nil {
		t.Errorf("absent: %v, %v", ok, err)
	}
	for name, want := range map[string]error{"refused": upstream.ErrRefused, "broken": upstream.ErrUnavailable} {
		if ok, err := c.Get(context.Background(), "/api/v1/namespaces/"+name, &object); ok || !errors.Is(err, want) {
			t.Errorf("%s: %v, %v", name, ok, err)
		}
	}
	server.Close() // fails at once, and is asked each time
	if _, err := c.Get(context.Background(), "/api/v1/namespaces/here", &object); !errors.Is(err, upstream.ErrUnavailable) {
		t.Errorf("nobody listens: %v", err)
	}
	if _, err := New("", server.URL, token, token); err == nil {
		t.Error("accepted an authority without a certificate")
	}
}

// A cluster that did not answer in time is not asked by the next one, who would wait too. One whose caller gave up may be well.
func TestSilentCluster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls, silent := 0, true
		c := &Client{client: upstream.Client{System: System("x"), URL: "http://x", TokenFile: "kube_test.go", HTTP: &http.Client{Timeout: answerLimit, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if silent {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})}}}
		get := func(ctx context.Context, wantCalls int, wantWait time.Duration, want error) {
			t.Helper()
			before, began := calls, time.Now()
			_, err := c.Get(ctx, "/api", &struct{}{})
			if waited := time.Since(began); !errors.Is(err, want) || calls-before != wantCalls || waited != wantWait {
				t.Errorf("%d calls, %s, %v, want %d, %s, %v", calls-before, waited, err, wantCalls, wantWait, want)
			}
		}
		short, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		get(short, 1, 2*time.Second, upstream.ErrUnavailable)
		get(t.Context(), 1, answerLimit, upstream.ErrUnavailable)
		get(t.Context(), 0, 0, upstream.ErrUnavailable)
		silent = false
		time.Sleep(silentFor)
		get(t.Context(), 1, 0, nil)
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
