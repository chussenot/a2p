// Command a2p-renew gives a2p another token for GitLab before the one it has ends. The platform runs it once a
// day (platform/a2p-server/). It is not part of the server, which can write to GitLab only what ADR-0007 says and
// can read no Secret.
//
//	a2p-renew --config FILE
//
// Two Secrets have a token each, with the day it ends, its number and that of its account in GitLab: a2p-gitlab for
// the server, a2p-renewer for this program. The second one can rotate tokens of the project's service accounts,
// and nothing else.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

const (
	server  = "a2p-gitlab"
	renewer = "a2p-renewer"

	lifetime = 30 * 24 * time.Hour
	early    = 10 * 24 * time.Hour // of its end, a token is renewed

	account = "/var/run/secrets/kubernetes.io/serviceaccount/"
)

func main() {
	path := flag.String("config", "", "the configuration of the server, of which gitlab.url and gitlab.project_id are read")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	r, err := configured(*path, log)
	if err == nil {
		// Long, for a new token that Kubernetes does not take at once.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err = r.run(ctx)
	}
	if err != nil {
		log.Error("failed", "error", err.Error())
		os.Exit(1) //nolint:gocritic // nothing is left to cancel
	}
}

func configured(path string, log *slog.Logger) (*renewal, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	gitlab, project, err := projectOf(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	ca, err := os.ReadFile(account + "ca.crt")
	if err != nil {
		return nil, err
	}
	authorities, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	if !authorities.AppendCertsFromPEM(ca) {
		return nil, errors.New("the cluster's certificate authority is not readable")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: authorities, MinVersion: tls.VersionTLS12}
	return &renewal{gitlab: gitlab, project: project, kubernetes: "https://kubernetes.default.svc",
		tokenFile: account + "token", http: upstream.HTTPClient(30*time.Second, transport),
		now: time.Now, pause: 5 * time.Second, log: log}, nil
}

func projectOf(config []byte) (address string, number int, err error) {
	var c struct {
		GitLab struct {
			URL     string `json:"url"`
			Project int    `json:"project_id"`
		} `json:"gitlab"`
	}
	if err := json.Unmarshal(config, &c); err != nil {
		return "", 0, err
	}
	if c.GitLab.URL == "" || c.GitLab.Project <= 0 {
		return "", 0, errors.New("gitlab.url or gitlab.project_id is missing")
	}
	return strings.TrimSuffix(c.GitLab.URL, "/"), c.GitLab.Project, nil
}

type renewal struct {
	gitlab     string
	project    int
	kubernetes string
	tokenFile  string // of this program's ServiceAccount
	http       *http.Client
	now        func() time.Time
	pause      time.Duration
	log        *slog.Logger
}

// credential is what a Secret says of a token.
type credential struct{ token, expires, user, id string }

// The server's comes first. When its new token is lost, somebody has to make one, and this program's own is not
// touched; when this program's own is lost, the server has 30 days.
func (r *renewal) run(ctx context.Context) error {
	_, own, err := r.read(ctx, renewer)
	if err != nil {
		return err
	}
	for _, name := range []string{server, renewer} {
		if err := r.renew(ctx, name, own.token); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (r *renewal) renew(ctx context.Context, name, by string) error {
	secret, c, err := r.read(ctx, name)
	if err != nil {
		return err
	}
	ends, _ := time.Parse(time.DateOnly, c.expires)
	if ends.Sub(r.now()) > early {
		r.log.Info("kept", "secret", name, "expires", c.expires)
		return nil
	}
	// GitLab revokes the former token as it makes the new one. So first, whether the new one can be written.
	if err := r.write(ctx, name, "?dryRun=All", secret); err != nil {
		return fmt.Errorf("nothing was renewed: %w", err)
	}
	former := c.id
	c, err = r.rotate(ctx, c, by)
	if err != nil {
		return err
	}
	r.log.Info("renewed", "secret", name, "expires", c.expires)
	for {
		var there credential
		if secret, there, err = r.read(ctx, name); err == nil {
			switch there.id {
			case c.id: // written, and the answer was lost
				return nil
			case former:
			default: // whoever made this one has revoked ours
				return fmt.Errorf("somebody put another token into the Secret while this one was on its way, and it stays")
			}
			if err = r.write(ctx, name, "", c.in(secret)); err == nil {
				return nil
			}
		}
		r.log.Warn("the new token is not in its Secret yet", "secret", name, "error", err.Error())
		select {
		case <-ctx.Done():
			return fmt.Errorf("the new token is lost, and the former one is revoked: scripts/a2p.sh cluster makes another: %w", err)
		case <-time.After(r.pause):
		}
	}
}

// Never repeated: without an answer the former token may be revoked, and is then refused.
func (r *renewal) rotate(ctx context.Context, c credential, by string) (credential, error) {
	path := fmt.Sprintf("/api/v4/projects/%d/service_accounts/%s/personal_access_tokens/%s/rotate", r.project, c.user, c.id)
	body, err := json.Marshal(map[string]string{"expires_at": r.now().UTC().Add(lifetime).Format(time.DateOnly)})
	if err != nil {
		return c, err
	}
	answer, err := r.call(ctx, http.MethodPost, r.gitlab+path, "PRIVATE-TOKEN", by, body)
	if err != nil {
		return c, fmt.Errorf("GitLab did not give a new token: %w", err)
	}
	var made struct {
		ID      jsontext.Value `json:"id"`
		Token   string         `json:"token"`
		Expires string         `json:"expires_at"`
	}
	if err := json.Unmarshal(answer, &made); err != nil {
		return c, errors.New("GitLab's answer has no new token")
	}
	next := credential{made.Token, made.Expires, c.user, string(made.ID)}
	return next, next.check()
}

var number = regexp.MustCompile(`^[1-9][0-9]*$`)

func (c credential) check() error {
	_, err := time.Parse(time.DateOnly, c.expires)
	if c.token == "" || err != nil || !number.MatchString(c.user) || !number.MatchString(c.id) {
		return errors.New("token, expires, user or id is missing or not what it should be")
	}
	return nil
}

// in returns the Secret with this credential, and with everything else as it was.
func (c credential) in(secret map[string]any) map[string]any {
	secret["data"] = map[string]any{"token": []byte(c.token), "expires": []byte(c.expires), "user": []byte(c.user), "id": []byte(c.id)}
	return secret
}

func (r *renewal) read(ctx context.Context, name string) (map[string]any, credential, error) {
	answer, err := r.kube(ctx, http.MethodGet, name, "", nil)
	if err != nil {
		return nil, credential{}, err
	}
	var secret map[string]any
	var s struct {
		Data struct {
			Token   []byte `json:"token"`
			Expires []byte `json:"expires"`
			User    []byte `json:"user"`
			ID      []byte `json:"id"`
		} `json:"data"`
	}
	if err := errors.Join(json.Unmarshal(answer, &secret), json.Unmarshal(answer, &s)); err != nil {
		return nil, credential{}, fmt.Errorf("the Secret %s is not readable", name) // the error can quote it
	}
	c := credential{string(s.Data.Token), string(s.Data.Expires), string(s.Data.User), string(s.Data.ID)}
	if err := c.check(); err != nil {
		return nil, c, fmt.Errorf("the Secret %s: %w", name, err)
	}
	return secret, c, nil
}

func (r *renewal) write(ctx context.Context, name, query string, secret map[string]any) error {
	body, err := json.Marshal(secret)
	if err != nil {
		return err
	}
	_, err = r.kube(ctx, http.MethodPut, name, query, body)
	return err
}

func (r *renewal) kube(ctx context.Context, method, name, query string, body []byte) ([]byte, error) {
	token, err := os.ReadFile(r.tokenFile) // each time: Kubernetes replaces it
	if err != nil {
		return nil, err
	}
	return r.call(ctx, method, r.kubernetes+"/api/v1/namespaces/a2p/secrets/"+name+query, "Authorization", "Bearer "+strings.TrimSpace(string(token)), body)
}

// call says in an error who was called and the status, and nothing of an answer, which can have a token.
func (r *renewal) call(ctx context.Context, method, address, header, value string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set(header, value)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, req.URL.Path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s %s: %s", method, req.URL.Path, resp.Status)
	}
	return answer, nil
}
