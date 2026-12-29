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
	"strings"
	"sync/atomic"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

const (
	answerLimit = 10 * time.Second
	// A call that failed sooner has cost nobody anything.
	silence = time.Second
	// silentFor is less than the time after which a Capacity is unknown, and less than between two looks at it.
	silentFor = 30 * time.Second
)

// Client reads from one cluster. Once a call was not answered in time, the others fail at once for silentFor: a
// server that waits for one cluster looks at nothing in the others.
type Client struct {
	client upstream.Client
	again  atomic.Int64 // when to ask again, in nanoseconds
}

// New reads the authority's certificate once. The name of the cluster is for the metrics, empty for that of a2p.
func New(name, address, caFile, tokenFile string) (*Client, error) {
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
	return &Client{client: upstream.Client{
		System: System(name), URL: address, TokenFile: tokenFile, Header: "Authorization", Prefix: "Bearer ",
		HTTP: upstream.HTTPClient(answerLimit, transport),
	}}, nil
}

// System is what metrics and /readyz call a cluster.
func System(name string) string { return strings.TrimSuffix("kubernetes/"+name, "/") }

// Get reads the object at an API path, and returns false when it does not exist.
func (c *Client) Get(ctx context.Context, path string, into any) (bool, error) {
	began := time.Now()
	if began.UnixNano() < c.again.Load() {
		return false, &upstream.Error{Method: http.MethodGet, Path: path, Err: upstream.ErrUnavailable}
	}
	answer, _, err := c.client.Get(ctx, path, nil)
	if errors.Is(err, upstream.ErrUnavailable) && time.Since(began) > silence && ctx.Err() == nil { // else the caller had no more time
		c.again.Store(time.Now().Add(silentFor).UnixNano())
	}
	if errors.Is(err, upstream.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, upstream.Decode(path, answer, into)
}
