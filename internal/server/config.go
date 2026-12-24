// Package server is a2p serve: the HTTP server through which agents discover, request,
// inspect, change and release Capacity. It keeps no state: GitLab and Kubernetes are read
// for each request.
package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json/v2" // v1 takes "Max" for "max"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// Config is the configuration file. docs/reference/cli.md describes it.
type Config struct {
	Listen     string     `json:"listen"`
	PublicURL  string     `json:"public_url"`
	TLS        *TLS       `json:"tls"`
	GitLab     GitLab     `json:"gitlab"`
	Kubernetes Kubernetes `json:"kubernetes"`
	LogLevel   slog.Level `json:"log_level"`
	Agents     []*Agent   `json:"agents"`
}

// TLS names the server's certificate.
type TLS struct {
	CertificateFile string `json:"certificate_file"`
	KeyFile         string `json:"key_file"`
}

// GitLab is the project the server writes merge requests to.
type GitLab struct {
	URL       string `json:"url"`
	ProjectID int    `json:"project_id"`
	Username  string `json:"username"`
	TokenFile string `json:"token_file"`
}

// Kubernetes is the cluster the server reads.
type Kubernetes struct {
	URL       string `json:"url"`
	CAFile    string `json:"ca_file"`
	TokenFile string `json:"token_file"`
}

// Agent is one client and what it may do.
type Agent struct {
	Name           string            `json:"name"`
	TokenSHA256    string            `json:"token_sha256"`
	Profile        string            `json:"profile"`
	MaxOpenChanges *int              `json:"max_open_changes"`
	Kinds          map[string]Policy `json:"kinds"`
}

// Policy limits a kind for an agent.
type Policy struct {
	Max map[string]int `json:"max"`
}

const defaultOpenChanges = 5

// LoadConfig reads the file and refuses anything it does not understand: a typing error in
// a limit must not lift it.
func LoadConfig(path string) (*Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(content, &c, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) check() error {
	for name, value := range map[string]string{
		"listen": c.Listen, "public_url": c.PublicURL,
		"gitlab.url": c.GitLab.URL, "gitlab.username": c.GitLab.Username, "gitlab.token_file": c.GitLab.TokenFile,
		"kubernetes.url": c.Kubernetes.URL, "kubernetes.ca_file": c.Kubernetes.CAFile, "kubernetes.token_file": c.Kubernetes.TokenFile,
	} {
		if value == "" {
			return fmt.Errorf("%s is missing", name)
		}
	}
	if c.GitLab.ProjectID < 1 {
		return errors.New("gitlab.project_id is missing")
	}
	if len(c.Agents) == 0 {
		return errors.New("agents is missing")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if c.TLS == nil && !c.loopback() {
		return fmt.Errorf("listen: %s is not loopback, so tls is required", c.Listen)
	}
	if c.TLS != nil && (c.TLS.CertificateFile == "" || c.TLS.KeyFile == "") {
		return errors.New("tls needs certificate_file and key_file")
	}
	if err := checkURL(c.PublicURL, "https"); err != nil {
		return fmt.Errorf("public_url: %w", err)
	}
	if err := checkURL(c.GitLab.URL, "https", "http"); err != nil {
		return fmt.Errorf("gitlab.url: %w", err)
	}
	if err := checkURL(c.Kubernetes.URL, "https"); err != nil {
		return fmt.Errorf("kubernetes.url: %w", err)
	}
	for _, file := range []string{c.GitLab.TokenFile, c.Kubernetes.TokenFile} {
		if content, err := os.ReadFile(file); err != nil {
			return err
		} else if len(bytes.TrimSpace(content)) == 0 {
			return fmt.Errorf("%s is empty", file)
		}
	}
	seen := map[string]bool{}
	for _, a := range c.Agents {
		if err := a.check(); err != nil {
			return fmt.Errorf("agent %q: %w", a.Name, err)
		}
		for _, value := range []string{a.Name, a.TokenSHA256, a.Profile} {
			if seen[value] {
				return fmt.Errorf("agent %q: %q is used twice", a.Name, value)
			}
			seen[value] = true
		}
	}
	return nil
}

func (a *Agent) check() error {
	if !capacity.ValidAgent(a.Name) {
		return errors.New("the name must have 1 to 39 lower-case letters, digits and hyphens, and start with a letter")
	}
	if b, err := hex.DecodeString(a.TokenSHA256); err != nil || len(b) != 32 {
		return errors.New("token_sha256 must have 64 hexadecimal digits")
	}
	a.TokenSHA256 = strings.ToLower(a.TokenSHA256)
	if u, err := url.Parse(a.Profile); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("profile must be an https address")
	}
	if a.MaxOpenChanges == nil {
		a.MaxOpenChanges = new(defaultOpenChanges)
	}
	if *a.MaxOpenChanges < 1 {
		return errors.New("max_open_changes must be at least 1")
	}
	if len(a.Kinds) == 0 {
		return errors.New("kinds is missing")
	}
	for name, policy := range a.Kinds {
		k := capacity.Lookup(name)
		if k == nil {
			return fmt.Errorf("there is no kind %q", name)
		}
		for parameter, limit := range policy.Max {
			i := slices.IndexFunc(k.Parameters, func(p capacity.Parameter) bool { return p.Name == parameter && p.Type == "integer" })
			if i < 0 {
				return fmt.Errorf("%s has no number %q", name, parameter)
			}
			if limit < k.Parameters[i].Minimum {
				return fmt.Errorf("%s: the limit of %s is below its minimum, %d", name, parameter, k.Parameters[i].Minimum)
			}
		}
	}
	return nil
}

// checkURL accepts a scheme and a host, and nothing after them.
func checkURL(address string, schemes ...string) error {
	u, err := url.Parse(address)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Host == "" || address != u.Scheme+"://"+u.Host {
		return fmt.Errorf("%q must be %s://host[:port], without a path", address, strings.Join(schemes, " or "))
	}
	return nil
}

// loopback says whether only this machine can reach the server.
func (c *Config) loopback() bool {
	host, _, _ := net.SplitHostPort(c.Listen)
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
