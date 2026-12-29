package capacity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The actions of a request.
const (
	Create  = "create"
	Change  = "change"
	Release = "release"
)

// Record is what a commit and its merge request repeat of a request, for people and to
// recover what the database lost. Those from before the registry have no ids.
type Record struct {
	Capacity   string     `json:"capacity"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Action     string     `json:"action"`
	Agent      string     `json:"agent"` // its name
	AgentID    string     `json:"agent_id,omitempty"`
	RequestID  string     `json:"request_id,omitempty"`
	Parameters Parameters `json:"parameters,omitempty"`
	// How and where the Capacity is made, and its id, when this is not as the code has it: a path says the
	// first three, but only once it is on main.
	Module    string `json:"module,omitempty"`
	Placement string `json:"placement,omitempty"`
	Format    int    `json:"format,omitempty"`
	UID       string `json:"uid,omitempty"`
	// A request has the digests of its key and its content, or the login of the administrator who
	// made it instead of the agent.
	Request       string `json:"request,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	Administrator string `json:"administrator,omitempty"`
}

// RequestDigest identifies a request by its agent and its idempotency key.
func RequestDigest(agent, key string) string { return digest([]byte(agent), []byte(key)) }

// Fingerprint identifies what was asked: the same key with another one is a mistake.
func Fingerprint(method, path string, body []byte) string {
	return digest([]byte(method), []byte(path), body)
}

func digest(parts ...[]byte) string {
	h := sha256.New()
	for i, part := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

var (
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	loginPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}$`)
	uidPattern    = regexp.MustCompile(`^cap-[0-9a-f]{32}$`)
	idsPattern    = regexp.MustCompile(`^agt-[0-9a-f]{32} req-[0-9a-f]{32}$`)
)

// ID is that of the request. One from before the registry has none: its key, which was used once,
// gives it always the same.
func (r Record) ID() string {
	if r.RequestID != "" {
		return r.RequestID
	}
	return "req-" + r.Request[:32]
}

// ValidAdministrator says whether a login of the database can be the author of a commit.
func ValidAdministrator(login string) bool { return loginPattern.MatchString(login) }

// IsAgentID says whether an owner is an id, which no name looks like.
func IsAgentID(owner string) bool { return strings.HasPrefix(owner, "agt-") }

// Same says whether two records are of one request. The agent can have been renamed between them.
func (r Record) Same(other Record) bool {
	if r.AgentID != "" && r.AgentID == other.AgentID {
		r.Agent = other.Agent
	}
	return r.json() == other.json()
}

// IsOfBranch says whether the server made this branch for the request.
func (r Record) IsOfBranch(branch string) bool {
	return strings.HasPrefix(branch, "a2p/"+r.Kind+"/"+r.Name+"/") && (r.RequestID == "" || strings.HasSuffix(branch, "/"+r.RequestID))
}

func (r Record) valid() error {
	k, name := ParseID(r.Capacity)
	switch {
	case k == nil || k.Name != r.Kind || name != r.Name:
		return errors.New("no such Capacity")
	case r.Action != Create && r.Action != Change && r.Action != Release:
		return errors.New("no such action")
	case (r.Action == Release) != (len(r.Parameters) == 0):
		return errors.New("parameters do not fit the action")
	case !ValidAgent(r.Agent):
		return errors.New("no such agent")
	case r.AgentID+r.RequestID != "" && !idsPattern.MatchString(r.AgentID+" "+r.RequestID):
		return errors.New("malformed id")
	case (r.Module+r.Placement+r.UID != "" || r.Format != 0) &&
		(!wordPattern.MatchString(r.Module) || !wordPattern.MatchString(r.Placement) || r.Format < 2 || !uidPattern.MatchString(r.UID) || r.RequestID == ""):
		return errors.New("not a way to make a Capacity")
	case r.Administrator != "":
		if !ValidAdministrator(r.Administrator) || r.Action != Release || r.RequestID == "" || r.Request+r.Fingerprint != "" {
			return errors.New("not a release by an administrator")
		}
	case !digestPattern.MatchString(r.Request) || !digestPattern.MatchString(r.Fingerprint):
		return errors.New("malformed digest")
	}
	if r.Action == Release {
		return nil
	}
	return k.Fits(r.Parameters)
}

func (r Record) json() string {
	// Only strings and whole numbers: it cannot fail.
	b, _ := json.Marshal(r)
	return string(b)
}

func parseRecord(line string) (Record, bool) {
	var r Record
	if DecodeStrict([]byte(line), &r) != nil || r.valid() != nil {
		return Record{}, false
	}
	return r, true
}

// Title is the subject of the commit and the title of the merge request.
func (r Record) Title() string {
	return fmt.Sprintf("chore(capacity): %s %s %s", r.Action, r.Kind, r.Name)
}

const commitRecord = "a2p-record: "

// CommitMessage ends with the trailers, which git can read on their own.
func (r Record) CommitMessage() string {
	origin := fmt.Sprintf("A2P-Request: %s\nA2P-Fingerprint: %s\n", r.Request, r.Fingerprint)
	if r.Administrator != "" {
		origin = fmt.Sprintf("A2P-Administrator: %s\n", r.Administrator)
	}
	return fmt.Sprintf("%s\n\n%s%s\n\nA2P-Capacity: %s\nA2P-Action: %s\nA2P-Agent: %s\nA2P-Agent-Id: %s\n%s%s\n%s",
		r.Title(), commitRecord, r.json(), r.Capacity, r.Action, r.Agent, r.AgentID, requestTrailer, r.RequestID, origin)
}

const requestTrailer = "A2P-Request-Id: "

// IsCommitOf says whether a commit was made for the request with this id.
func IsCommitOf(message, requestID string) bool {
	if r, ok := ParseCommitMessage(message); ok && r.RequestID == "" {
		return r.ID() == requestID
	}
	return slices.Contains(strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n"), requestTrailer+requestID)
}

// ParseCommitMessage returns the record of a commit made by the server.
func ParseCommitMessage(message string) (Record, bool) {
	for line := range strings.Lines(message) {
		if s, ok := strings.CutPrefix(strings.TrimSpace(line), commitRecord); ok {
			return parseRecord(s)
		}
	}
	return Record{}, false
}

const fence = "```"

// Description is the text of the merge request, for whoever decides, with the record in it. A release can leave
// something behind.
func (r Record) Description(remains string) string {
	var b strings.Builder
	author := "agent"
	if r.Administrator != "" {
		author = "administrator"
		fmt.Fprintf(&b, "Administrator `%s` asks to %s the Capacity `%s` of the agent `%s`, with `a2p capacity release`.\n", r.Administrator, r.Action, r.Capacity, r.Agent)
	} else {
		fmt.Fprintf(&b, "Agent `%s` asks to %s the Capacity `%s`, through `a2p serve`.\n", r.Agent, r.Action, r.Capacity)
	}
	if k := Lookup(r.Kind); r.Action == Release && k != nil {
		fmt.Fprintf(&b, "\n**Merging destroys %s.**\n", k.Loss)
		if remains != "" {
			fmt.Fprintf(&b, "\n%s\n", remains)
		}
	}
	fmt.Fprintf(&b, "\nNothing happens until this is merged. Merge without squashing: the commit names the %s.\n", author)
	fmt.Fprintf(&b, "\nRecord of the request, to recover the registry from:\n\n%sjson\n%s\n%s\n", fence, r.json(), fence)
	return b.String()
}

// ParseDescription returns the record of a merge request opened by the server.
func ParseDescription(description string) (Record, bool) {
	_, rest, ok := strings.Cut(strings.ReplaceAll(description, "\r\n", "\n"), "\n"+fence+"json\n")
	if !ok {
		return Record{}, false
	}
	line, _, ok := strings.Cut(rest, "\n"+fence)
	if !ok {
		return Record{}, false
	}
	return parseRecord(line)
}
