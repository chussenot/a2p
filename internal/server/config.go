// Package server is a2p serve: the HTTP server through which agents discover, request,
// inspect, change and release Capacity. Its state is in the database: the
// agents, what they requested and what was last observed. A background observes GitLab and the
// engines, through the modules of the run plane; a write reads GitLab too.
package server

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2" // v1 takes "Max" for "max"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/ucp"
)

// Config is the configuration file. docs/reference/cli.md describes it.
type Config struct {
	Listen string `json:"listen"`
	// AgentProfileNetworks are the networks that are not public and from which profiles of agents are fetched.
	AgentProfileNetworks []netip.Prefix `json:"agent_profile_networks"`
	// MetricsListen is where /metrics is, in plain HTTP. Without it the server has none.
	MetricsListen string     `json:"metrics_listen"`
	PublicURL     string     `json:"public_url"`
	TLS           *TLS       `json:"tls"`
	GitLab        GitLab     `json:"gitlab"`
	Kubernetes    Kubernetes `json:"kubernetes"`
	// Clusters are the further ones, by the names that placements give them (ADR-0025).
	Clusters map[string]Kubernetes `json:"clusters"`
	Database Database              `json:"database"`
	LogLevel slog.Level            `json:"log_level"`

	// Placements and Offerings add to what the code offers. The registry of modules checks them.
	Placements []capacity.Placement `json:"placements"`
	Offerings  []capacity.Offering  `json:"offerings"`

	// Agents is where the agents were before the registry: only to say what to do.
	Agents jsontext.Value `json:"agents"`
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
	// TokenExpiresFile has the day on which the token ends, written by whoever made it: a token with the
	// rights of the server cannot read its own.
	TokenExpiresFile string `json:"token_expires_file"`
}

// Kubernetes is a cluster that the server reads.
type Kubernetes struct {
	URL       string `json:"url"`
	CAFile    string `json:"ca_file"`
	TokenFile string `json:"token_file"`
}

// Database is where the agents and their requests are.
type Database struct {
	URLFile string `json:"url_file"`
}

// LoadConfig reads the file and refuses anything it does not understand: a typing error in
// a field must not go unnoticed.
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
	if c.Agents != nil {
		return errors.New("agents are no longer in this file: a2p agent import --config <file> records them, then remove them from it")
	}
	for name, value := range map[string]string{
		"listen": c.Listen, "public_url": c.PublicURL,
		"gitlab.url": c.GitLab.URL, "gitlab.username": c.GitLab.Username, "gitlab.token_file": c.GitLab.TokenFile,
		"database.url_file": c.Database.URLFile,
	} {
		if value == "" {
			return fmt.Errorf("%s is missing", name)
		}
	}
	if c.GitLab.ProjectID < 1 {
		return errors.New("gitlab.project_id is missing")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if c.MetricsListen != "" {
		if _, _, err := net.SplitHostPort(c.MetricsListen); err != nil {
			return fmt.Errorf("metrics_listen: %w", err)
		}
		if c.MetricsListen == c.Listen {
			return errors.New("metrics_listen is the address of agents, who may not read metrics")
		}
	}
	if c.TLS == nil && !c.loopback() {
		return fmt.Errorf("listen: %s is not loopback, so tls is required", c.Listen)
	}
	if c.TLS != nil && (c.TLS.CertificateFile == "" || c.TLS.KeyFile == "") {
		return errors.New("tls needs certificate_file and key_file")
	}
	for _, network := range c.AgentProfileNetworks {
		if !network.IsValid() || network != network.Masked() || ucp.NeverAllowed(network) {
			return fmt.Errorf("agent_profile_networks: %s is not a network, or contains addresses of this machine or of its link", network)
		}
	}
	if err := checkURL(c.PublicURL, "https"); err != nil {
		return fmt.Errorf("public_url: %w", err)
	}
	if err := checkURL(c.GitLab.URL, "https", "http"); err != nil {
		return fmt.Errorf("gitlab.url: %w", err)
	}
	if err := checkToken(c.GitLab.TokenFile); err != nil {
		return err
	}
	if err := c.Kubernetes.check(); err != nil {
		return fmt.Errorf("kubernetes.%w", err)
	}
	addresses := map[string]string{c.Kubernetes.URL: "kubernetes"}
	for _, name := range slices.Sorted(maps.Keys(c.Clusters)) {
		if !capacity.ValidWord(name) {
			return fmt.Errorf("clusters: %q must have 1 to 32 lower-case letters, digits and hyphens, start with a letter and not end with a hyphen", name)
		}
		if err := c.Clusters[name].check(); err != nil {
			return fmt.Errorf("clusters.%s.%w", name, err)
		}
		if other, taken := addresses[c.Clusters[name].URL]; taken {
			return fmt.Errorf("clusters.%s.url is that of %s: one cluster has one name", name, other)
		}
		addresses[c.Clusters[name].URL] = "clusters." + name
	}
	for _, p := range c.Placements {
		if _, ok := c.Clusters[p.Cluster]; !ok && p.Cluster != "" {
			return fmt.Errorf("placement %q: clusters has no %q", p.Name, p.Cluster)
		}
	}
	if file := c.GitLab.TokenExpiresFile; file != "" {
		if _, err := dayIn(file); err != nil {
			return fmt.Errorf("gitlab.token_expires_file: %w", err)
		}
	}
	return nil
}

func (k Kubernetes) check() error {
	if k.CAFile == "" {
		return errors.New("ca_file is missing")
	}
	if err := checkURL(k.URL, "https"); err != nil {
		return fmt.Errorf("url: %w", err)
	}
	if err := checkToken(k.TokenFile); err != nil {
		return fmt.Errorf("token_file: %w", err)
	}
	return nil
}

func checkToken(file string) error {
	content, err := os.ReadFile(file)
	if err == nil && len(bytes.TrimSpace(content)) == 0 {
		err = fmt.Errorf("%s is empty", file)
	}
	return err
}

// checkURL accepts a scheme and a host, and nothing after them.
func checkURL(address string, schemes ...string) error {
	u, err := url.Parse(address)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Host == "" || address != u.Scheme+"://"+u.Host {
		return fmt.Errorf("%q must be %s://host[:port], without a path", address, strings.Join(schemes, " or "))
	}
	return nil
}

// Project is the client of GitLab that the server and its modules share.
func (c *Config) Project() *gitlab.Project {
	return gitlab.New(c.GitLab.URL, c.GitLab.ProjectID, c.GitLab.Username, c.GitLab.TokenFile)
}

// Kube has a client for each cluster, by the name that placements give it: that of a2p has none.
func (c *Config) Kube() (map[string]*kube.Client, error) {
	clients := map[string]*kube.Client{}
	var err error
	if clients[""], err = kube.New("", c.Kubernetes.URL, c.Kubernetes.CAFile, c.Kubernetes.TokenFile); err != nil {
		return nil, err
	}
	for name, k := range c.Clusters {
		if clients[name], err = kube.New(name, k.URL, k.CAFile, k.TokenFile); err != nil {
			return nil, err
		}
	}
	return clients, nil
}

// loopback says whether only this machine can reach the server.
func (c *Config) loopback() bool {
	host, _, _ := net.SplitHostPort(c.Listen)
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
