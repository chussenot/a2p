// Package upstream calls the two systems the server depends on, GitLab and Kubernetes, and
// sorts their failures. It can read and create, and nothing else: a method that updates or
// deletes does not exist.
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// What a failed call means. An Unavailable write may have been carried out.
var (
	ErrNotFound    = errors.New("not found")
	ErrInvalid     = errors.New("invalid request")
	ErrConflict    = errors.New("conflict")
	ErrRefused     = errors.New("refused")
	ErrUnavailable = errors.New("unavailable")
)

// Error says which call failed, without its query, its headers or the answer's body, so
// that it can be logged. Status is 0 when there was no answer.
type Error struct {
	Method, Path string
	Status       int
	Err          error
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s %s: %d: %v", e.Method, e.Path, e.Status, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Client calls one system.
type Client struct {
	System    string // as the metrics call it
	URL       string // without a final slash
	TokenFile string // read at each call: a rotation needs no restart
	Header    string // the header that carries the token
	Prefix    string // what comes before the token in it
	HTTP      *http.Client
}

// HTTPClient returns a client with a time limit per call. It uses no proxy and follows no
// redirect, which would take the token elsewhere.
func HTTPClient(timeout time.Duration, transport *http.Transport) *http.Client {
	transport.Proxy = nil
	return &http.Client{
		Timeout:       timeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

const maxBody = 16 << 20

// Get reads. The answer's header is returned for its pagination.
func (c *Client) Get(ctx context.Context, path string, query url.Values) ([]byte, http.Header, error) {
	return c.do(ctx, http.MethodGet, path, query, nil)
}

// Post creates.
func (c *Client) Post(ctx context.Context, path string, body any) ([]byte, error) {
	content, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	answer, _, err := c.do(ctx, http.MethodPost, path, nil, content)
	return answer, err
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body []byte) (_ []byte, _ http.Header, err error) {
	defer func(began time.Time) { Observe(c.System, began, err) }(time.Now())
	fail := func(status int, err error) error { return &Error{method, path, status, err} }
	token, err := os.ReadFile(c.TokenFile)
	if err != nil {
		return nil, nil, fail(0, fmt.Errorf("%w: no token", ErrRefused))
	}
	address := c.URL + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, nil, fail(0, ErrInvalid)
	}
	req.Header.Set(c.Header, c.Prefix+strings.TrimSpace(string(token)))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, fail(0, ErrUnavailable)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil || len(answer) > maxBody:
		return nil, nil, fail(resp.StatusCode, ErrUnavailable)
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return answer, resp.Header, nil
	case resp.StatusCode == http.StatusNotFound:
		err = ErrNotFound
	case resp.StatusCode == http.StatusBadRequest:
		err = ErrInvalid
	case resp.StatusCode == http.StatusConflict:
		err = ErrConflict
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		err = ErrUnavailable
	default:
		err = ErrRefused
	}
	if errors.Is(err, ErrRefused) || errors.Is(err, ErrUnavailable) {
		// Whoever answered may not be the system: a connection can outlive the pod it led to.
		c.HTTP.CloseIdleConnections()
	}
	return nil, nil, fail(resp.StatusCode, err)
}

// Decode reads an answer. One that is not what its system documents is a failure of that
// system.
func Decode(path string, answer []byte, into any) error {
	if err := json.Unmarshal(answer, into); err != nil {
		return &Error{http.MethodGet, path, http.StatusOK, ErrUnavailable}
	}
	return nil
}
