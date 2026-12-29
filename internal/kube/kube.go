// Package kube reads single objects from the Kubernetes API.
package kube

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

// Client reads from one cluster.
type Client struct{ client upstream.Client }

// New reads the authority's certificate once.
func New(address, caFile, tokenFile string) (*Client, error) {
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("%s: no certificate", caFile)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &Client{upstream.Client{
		System: "kubernetes", URL: address, TokenFile: tokenFile, Header: "Authorization", Prefix: "Bearer ",
		HTTP: upstream.HTTPClient(10*time.Second, transport),
	}}, nil
}

// Get reads the object at an API path, and returns false when it does not exist.
func (c *Client) Get(ctx context.Context, path string, into any) (bool, error) {
	answer, _, err := c.client.Get(ctx, path, nil)
	if errors.Is(err, upstream.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, upstream.Decode(path, answer, into)
}
