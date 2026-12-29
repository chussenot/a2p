// Package ucp is the server's side of the Universal Commerce Protocol: its business
// profile, the resolution of an agent's profile, the negotiation, and the envelopes.
package ucp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// Version is the version of UCP the server speaks, the only one.
	Version = "2026-08-25"
	// Version20261224 is the first version of the service, of the capability and of their schemas.
	Version20261224 = "2026-12-24"
	// Version20261225 adds the listed values and the immutability of a parameter, the kinds
	// that can be attached, the connection of a Capacity and the outcome in_use (ADR-0016).
	Version20261225 = "2026-12-25"
	// Version20270101 names no engine, describes plans, and has one form for every connection. A kind that is
	// added later belongs to it: its schemas say that kinds, interfaces and attributes can be added (ADR-0023).
	Version20270101 = "2027-01-01"
	// ServiceName is the key of the service in the profile.
	ServiceName = "io.github.chussenot.platform"
	// CapabilityName is the key of the capability in the profile and in each envelope.
	CapabilityName = "io.github.chussenot.platform.capacity"

	specURL   = "https://chussenot.github.io/a2p/reference/capacity-api/"
	schemaURL = "https://chussenot.github.io/a2p/ucp/"
)

// Versions are those of the capability that the server has, the oldest first. They are dates,
// so the later of two is the greater text. The files of each are in docs/ucp/<version>/.
var Versions = []string{Version20261224, Version20261225, Version20270101}

// introduced has the version of each outcome that the first version does not have.
var introduced = map[string]string{"in_use": Version20261225}

// HasOutcome says whether a version of the capability has this code of a business outcome.
func HasOutcome(version, code string) bool { return introduced[code] <= version }

// Error is a protocol error: an HTTP status with a code and a content. Its JSON is the
// body of the answer.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Content string `json:"content"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Content }

// ErrIncompatible means that the agent's profile is valid and has no common capability:
// the outcome capabilities_incompatible, with the HTTP status 200.
var ErrIncompatible = errors.New("no common capability")

// Envelope is the member `ucp` of an answer.
type Envelope struct {
	Version      string              `json:"version"`
	Status       string              `json:"status"`
	Capabilities map[string][]Entity `json:"capabilities"`
}

// Entity is a negotiated capability.
type Entity struct {
	Version string `json:"version"`
}

// Message says why a request that was understood cannot be satisfied.
type Message struct {
	Type     string `json:"type"`
	Code     string `json:"code"`
	Path     string `json:"path,omitempty"`
	Content  string `json:"content"`
	Severity string `json:"severity"`
}

// Success is the envelope of an answer that carries what was asked for, in the version of the
// capability that was negotiated.
func Success(version string) Envelope { return envelope("success", version) }

// Failure is the envelope of a business outcome.
func Failure(version string) Envelope { return envelope("error", version) }

// IncompatibleEnvelope is the envelope of the outcome capabilities_incompatible.
func IncompatibleEnvelope() Envelope {
	return Envelope{Version: Version, Status: "error", Capabilities: map[string][]Entity{}}
}

func envelope(status, version string) Envelope {
	return Envelope{Version: Version, Status: status, Capabilities: map[string][]Entity{
		CapabilityName: {{Version: version}},
	}}
}

// ProfileHandler serves the business profile of a server whose address is publicURL.
func ProfileHandler(publicURL string) http.Handler {
	type object = map[string]any
	// One entry per version, each with the files of its own directory; one page and one endpoint.
	var services, capabilities []object
	for _, version := range Versions {
		services = append(services, object{
			"version":   version,
			"spec":      specURL,
			"transport": "rest",
			"endpoint":  strings.TrimSuffix(publicURL, "/") + "/v1",
			"schema":    schemaURL + version + "/rest.openapi.json",
		})
		capabilities = append(capabilities, object{
			"version": version,
			"spec":    specURL,
			"schema":  schemaURL + version + "/capacity.json",
		})
	}
	body, err := json.Marshal(object{"ucp": object{
		"version":          Version,
		"services":         object{ServiceName: services},
		"capabilities":     object{CapabilityName: capabilities},
		"payment_handlers": object{},
	}})
	if err != nil {
		panic(err) // maps of strings always encode
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(&Error{Code: "method_not_allowed", Content: "The profile can only be read."})
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	})
}
