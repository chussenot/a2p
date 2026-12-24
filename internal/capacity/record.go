package capacity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The actions of a request.
const (
	Create  = "create"
	Change  = "change"
	Release = "release"
)

// Record is what a commit and its merge request keep of a request. GitLab is the only
// memory the server has: a repeated request is recognised by its digests, and a request that
// was cut off is completed from the record of its commit.
type Record struct {
	Capacity    string     `json:"capacity"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Action      string     `json:"action"`
	Agent       string     `json:"agent"`
	Parameters  Parameters `json:"parameters,omitempty"`
	Request     string     `json:"request"`
	Fingerprint string     `json:"fingerprint"`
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

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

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
	case !digestPattern.MatchString(r.Request) || !digestPattern.MatchString(r.Fingerprint):
		return errors.New("malformed digest")
	}
	return nil
}

func (r Record) json() string {
	// Only strings and whole numbers: it cannot fail.
	b, _ := json.Marshal(r)
	return string(b)
}

func parseRecord(line string) (Record, bool) {
	var r Record
	if decodeStrict([]byte(line), &r) != nil || r.valid() != nil {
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
	return fmt.Sprintf("%s\n\n%s%s\n\nA2P-Capacity: %s\nA2P-Action: %s\nA2P-Agent: %s\nA2P-Request: %s\nA2P-Fingerprint: %s\n",
		r.Title(), commitRecord, r.json(), r.Capacity, r.Action, r.Agent, r.Request, r.Fingerprint)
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

// Description is the text of the merge request, for whoever decides, with the record in it.
func (r Record) Description() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Agent `%s` asks to %s the Capacity `%s`, through `a2p serve`.\n", r.Agent, r.Action, r.Capacity)
	if k := Lookup(r.Kind); r.Action == Release && k != nil {
		fmt.Fprintf(&b, "\n**Merging destroys %s.**\n", k.Loss)
	}
	b.WriteString("\nNothing happens until this is merged. Merge without squashing: the commit names the agent.\n")
	fmt.Fprintf(&b, "\nRecord of the request, which the server reads back:\n\n%sjson\n%s\n%s\n", fence, r.json(), fence)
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

// Branch is the branch of the n-th request for a Capacity. GitLab creates it once, which is
// what keeps two requests at the same time from both being accepted.
func Branch(kind, name string, n int) string { return fmt.Sprintf("a2p/%s/%s/%d", kind, name, n) }

// BranchNumber returns n, or 0 when the branch is not one of this Capacity.
func BranchNumber(branch, kind, name string) int {
	s, ok := strings.CutPrefix(branch, "a2p/"+kind+"/"+name+"/")
	n, err := strconv.Atoi(s)
	if !ok || err != nil || n < 1 {
		return 0
	}
	return n
}
