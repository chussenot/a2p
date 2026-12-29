package kube

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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
	server.Close()
	if _, err := c.Get(context.Background(), "/api/v1/namespaces/here", &object); !errors.Is(err, upstream.ErrUnavailable) {
		t.Errorf("nobody listens: %v", err)
	}
	if _, err := New("", server.URL, token, token); err == nil {
		t.Error("accepted an authority without a certificate")
	}
}
