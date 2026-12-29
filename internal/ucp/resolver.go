package ucp

import (
	"context"
	"crypto/tls"
	"encoding/json/v2" // v1 takes "UCP" for "ucp" and accepts a member twice
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// One member of a dictionary of RFC 8941: its key, and its value when that is a string.
var dictionaryMember = func() *regexp.Regexp {
	const (
		key    = `[a-z*][a-z0-9_.*-]*`
		str    = `"(?:[ !#-\[\]-~]|\\["\\])*"`
		bare   = `(?:-?[0-9]{1,12}\.[0-9]{1,3}|-?[0-9]{1,15}|` + str + "|[A-Za-z*][A-Za-z0-9!#$%&'*+.^_`|~:/-]*" + `|:[A-Za-z0-9+/=]*:|\?[01])`
		params = `(?:; *` + key + `(?:=` + bare + `)?)*`
		inner  = `\( *(?:` + bare + params + `(?: +` + bare + params + `)*)? *\)`
	)
	return regexp.MustCompile(`^(` + key + `)(?:=(?:(` + str + `)|` + bare + `|` + inner + `))?` + params)
}()

// AgentProfile returns the address of the agent's profile, from the header UCP-Agent.
func AgentProfile(header http.Header) (string, error) {
	invalid := func(content string) (string, error) {
		return "", &Error{http.StatusBadRequest, "invalid_profile_url", content}
	}
	rest := strings.Trim(strings.Join(header.Values("UCP-Agent"), ", "), " ")
	if rest == "" {
		return invalid(`The header UCP-Agent is missing. It must be: profile="https://..."`)
	}
	var profile string
	for {
		m := dictionaryMember.FindStringSubmatch(rest)
		if m == nil {
			return invalid("The header UCP-Agent is not a dictionary of RFC 8941.")
		}
		if m[1] == "profile" { // the last one wins, whatever its type
			profile = m[2]
		}
		rest = strings.TrimLeft(rest[len(m[0]):], " \t")
		if rest == "" {
			break
		}
		if rest[0] != ',' {
			return invalid("The header UCP-Agent is not a dictionary of RFC 8941.")
		}
		rest = strings.TrimLeft(rest[1:], " \t")
	}
	if profile == "" {
		return invalid("The header UCP-Agent has no string member profile.")
	}
	profile = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(profile[1 : len(profile)-1])
	u, err := url.Parse(profile)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return invalid("The profile in the header UCP-Agent is not an https address.")
	}
	return profile, nil
}

const (
	fetchTimeout = 5 * time.Second
	maxProfile   = 256 << 10
	minAge       = time.Minute
	maxAge       = time.Hour
	failureAge   = 10 * time.Second
)

// Resolver fetches the profiles of agents and negotiates with them. It is safe for
// concurrent use.
type Resolver struct {
	client *http.Client
	now    func() time.Time

	mu sync.Mutex
	// shortcut: never evicted, bound it if addresses the registry of agents does not name are ever accepted
	profiles map[string]*cached
}

// cached is the result of the last negotiation with one profile. Its lock is held during
// the fetch, so that concurrent requests wait for one fetch.
type cached struct {
	mu      sync.Mutex
	version string
	err     error
	expires time.Time
}

var errSpecialUse = errors.New("special-use address")

// NeverAllowed says whether a network has addresses that no configuration opens: this machine, the
// link-local ones, and where AWS and Google Cloud give credentials to a machine.
func NeverAllowed(network netip.Prefix) bool {
	for _, block := range []string{"127.0.0.0/8", "169.254.0.0/16", "::1/128", "fe80::/10", "fd00:ec2::/32", "fd20:ce::/32"} {
		if network.Overlaps(netip.MustParsePrefix(block)) {
			return true
		}
	}
	return false
}

// NewResolver returns a resolver that connects to public addresses, to those in networks, and to loopback if
// allowLoopback. The networks are never NeverAllowed.
func NewResolver(allowLoopback bool, networks ...netip.Prefix) *Resolver {
	dialer := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		ip := ap.Addr().Unmap()
		if public(ip) || allowLoopback && ip.IsLoopback() ||
			slices.ContainsFunc(networks, func(n netip.Prefix) bool { return n.Contains(ip) }) {
			return nil
		}
		return errSpecialUse
	}}
	return &Resolver{
		client: &http.Client{
			// No Proxy: the check above would see the proxy's address instead of the profile's.
			Transport:     &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Timeout:       fetchTimeout,
		},
		now:      time.Now,
		profiles: map[string]*cached{},
	}
}

// The special-use blocks (RFC 6890 and the IANA registries) that are inside 0.0.0.0/0 and
// 2000::/3, the only IPv6 block in public use.
var specialUse = func() (blocks []netip.Prefix) {
	for _, block := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		blocks = append(blocks, netip.MustParsePrefix(block))
	}
	return blocks
}()

var publicIPv6 = netip.MustParsePrefix("2000::/3")

func public(ip netip.Addr) bool {
	for _, block := range specialUse {
		if block.Contains(ip) {
			return false
		}
	}
	return ip.Is4() || publicIPv6.Contains(ip)
}

// Negotiate returns the latest version of the capability that the server has and that the
// profile at profileURL declares, as the resolver last read it, or else an *Error or
// ErrIncompatible.
func (r *Resolver) Negotiate(ctx context.Context, profileURL string) (string, error) {
	r.mu.Lock()
	c := r.profiles[profileURL]
	if c == nil {
		c = &cached{}
		r.profiles[profileURL] = c
	}
	r.mu.Unlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if r.now().Before(c.expires) {
		return c.version, c.err
	}
	// Others wait for this fetch: it goes on when the request that started it is gone.
	body, age, err := r.fetch(context.WithoutCancel(ctx), profileURL)
	version := ""
	if err == nil {
		version, err = negotiate(body)
	}
	c.version, c.err, c.expires = version, err, r.now().Add(age)
	return version, err
}

// fetch returns the document at profileURL and for how long to keep it.
func (r *Resolver) fetch(ctx context.Context, profileURL string) ([]byte, time.Duration, error) {
	unreachable := func(reason string) ([]byte, time.Duration, error) {
		return nil, failureAge, &Error{http.StatusFailedDependency, "profile_unreachable", "The profile could not be fetched: " + reason + "."}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, profileURL, nil)
	if err != nil {
		return nil, failureAge, &Error{http.StatusBadRequest, "invalid_profile_url", "The address of the profile is not valid."}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		var dns *net.DNSError
		if errors.As(err, &dns) {
			return nil, failureAge, &Error{http.StatusBadRequest, "invalid_profile_url", "The host of the profile does not resolve."}
		}
		return unreachable(reason(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return unreachable(fmt.Sprintf("its host answered with the status %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProfile+1))
	if err != nil {
		return unreachable(reason(err))
	}
	if len(body) > maxProfile {
		return unreachable("it is larger than 256 KiB")
	}
	return body, freshness(resp.Header), nil
}

// reason says why a fetch failed without the addresses that Go's own message has.
func reason(err error) string {
	var certificate *tls.CertificateVerificationError
	var network net.Error
	switch {
	case errors.Is(err, errSpecialUse):
		return "its host has a special-use address"
	case errors.As(err, &certificate):
		return "the certificate of its host is not trusted"
	case errors.As(err, &network) && network.Timeout():
		return "its host did not answer in time"
	}
	return "the connection failed"
}

func freshness(header http.Header) time.Duration {
	for _, directive := range strings.Split(strings.Join(header.Values("Cache-Control"), ","), ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(directive), "=")
		if !strings.EqualFold(name, "max-age") {
			continue
		}
		seconds, err := strconv.Atoi(strings.Trim(value, `"`))
		if err != nil {
			return minAge
		}
		return time.Duration(min(max(seconds, int(minAge.Seconds())), int(maxAge.Seconds()))) * time.Second
	}
	return minAge
}

// negotiate checks a platform profile as the design lists it, since the standard library
// has no JSON Schema, then looks for the latest version of the capability that the server has.
func negotiate(body []byte) (string, error) {
	malformed := func(content string) (string, error) {
		return "", &Error{http.StatusUnprocessableEntity, "profile_malformed", "The profile is not valid: " + content + "."}
	}
	var document map[string]any
	if json.Unmarshal(body, &document) != nil || document == nil {
		return malformed("it is not a JSON object")
	}
	ucp, _ := document["ucp"].(map[string]any)
	version := ucp["version"]
	if !isDate(version) {
		return malformed("ucp.version is not a date")
	}
	// Before the rest, which is the shape of this version.
	if version != Version {
		return "", &Error{http.StatusUnprocessableEntity, "version_unsupported",
			fmt.Sprintf("Version %s of UCP is not supported. This server supports %s.", version, Version)}
	}
	if !isRegistry(ucp["services"], func(service map[string]any) bool {
		transport := service["transport"]
		needsSchema := transport == "rest" || transport == "mcp" || transport == "embedded"
		return isText(transport) && isText(service["spec"]) && (!needsSchema || isText(service["schema"]))
	}) {
		return malformed("ucp.services is missing, or a service lacks its version, transport, spec or schema")
	}
	if !isRegistry(ucp["payment_handlers"], func(map[string]any) bool { return true }) {
		return malformed("ucp.payment_handlers is missing, or a handler lacks its version")
	}
	capabilities, declared := ucp["capabilities"]
	if !declared {
		return "", ErrIncompatible
	}
	if !isRegistry(capabilities, func(capability map[string]any) bool {
		return isText(capability["spec"]) && isText(capability["schema"])
	}) {
		return malformed("a capability lacks its version, spec or schema")
	}
	entries, _ := capabilities.(map[string]any)[CapabilityName].([]any)
	latest := ""
	for _, entry := range entries {
		if version, _ := entry.(map[string]any)["version"].(string); slices.Contains(Versions, version) {
			latest = max(latest, version)
		}
	}
	if latest == "" {
		return "", ErrIncompatible
	}
	return latest, nil
}

// isRegistry reports whether v is an object of arrays of objects that each have a version
// that is a date and are valid.
func isRegistry(v any, valid func(map[string]any) bool) bool {
	registry, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for _, v := range registry {
		entries, ok := v.([]any)
		if !ok {
			return false
		}
		for _, v := range entries {
			entry, ok := v.(map[string]any)
			if !ok || !isDate(entry["version"]) || !valid(entry) {
				return false
			}
		}
	}
	return true
}

func isText(v any) bool {
	s, ok := v.(string)
	return ok && s != ""
}

func isDate(v any) bool {
	s, _ := v.(string)
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}
