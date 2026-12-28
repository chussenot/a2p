package main

import (
	"context"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

// agent is a2p agent: an administrator manages the agents. A token is alone on stdout, so
// that it can be redirected to a file; what else there is to say goes to stderr.
func agent(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	flags, file := administratorFlags()
	var names []string // set once the options are parsed
	wantNames, required := 1, []string{}
	var do func(context.Context, *pgxpool.Pool) error

	switch command := args[0]; command {
	case "create":
		wantNames, required = 0, []string{"name", "owner", "profile", "policy"}
		var a store.Agent
		flags.StringVar(&a.Name, "name", "", "")
		flags.StringVar(&a.Owner, "owner", "", "")
		flags.StringVar(&a.Description, "description", "", "")
		flags.StringVar(&a.Profile, "profile", "", "")
		policy := flags.String("policy", "", "")
		do = func(ctx context.Context, pool *pgxpool.Pool) (err error) {
			if a.Policy, err = readPolicy(*policy); err != nil {
				return err
			}
			created, token, err := store.CreateAgent(ctx, pool, a)
			if err != nil {
				return err
			}
			fmt.Fprintf(stderr, "created %s, %s\n", created.Name, created.ID)
			printOpened(stderr, a.Policy)
			return printToken("agent", token, stdout, stderr)
		}
	case "list":
		wantNames = 0
		asJSON := flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			agents, err := store.Agents(ctx, pool)
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(stdout, agents...)
			}
			return printAgents(stdout, agents)
		}
	case "inspect":
		asJSON := flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			record, err := store.InspectAgent(ctx, pool, names[0])
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(stdout, record)
			}
			return printRecord(stdout, record)
		}
	case "update":
		var changes store.AgentChanges
		optional(flags, "name", &changes.Name)
		optional(flags, "owner", &changes.Owner)
		optional(flags, "description", &changes.Description)
		optional(flags, "profile", &changes.Profile)
		var policy *string // empty is an error, not "no change": a shell's unset variable
		optional(flags, "policy", &policy)
		do = func(ctx context.Context, pool *pgxpool.Pool) (err error) {
			if policy != nil {
				if changes.Policy, err = readPolicy(*policy); err != nil {
					return err
				}
			}
			changed, err := store.UpdateAgent(ctx, pool, names[0], changes)
			if err != nil {
				return err
			}
			if !changed {
				fmt.Fprintln(stdout, "nothing to change")
				return nil
			}
			fmt.Fprintf(stdout, "updated %s\n", names[0])
			if changes.Policy != nil {
				printOpened(stdout, changes.Policy)
			}
			return nil
		}
	case "rotate-token":
		overlap := flags.Duration("overlap", 0, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			token, err := store.RotateToken(ctx, pool, names[0], *overlap)
			if err != nil {
				return err
			}
			return printToken("agent", token, stdout, stderr)
		}
	case "revoke-token":
		wantNames = 2
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			if err := store.RevokeToken(ctx, pool, names[0], names[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "revoked %s of %s\n", names[1], names[0])
			return nil
		}
	case "suspend", "reactivate", "revoke":
		status := map[string]string{"suspend": store.Suspended, "reactivate": store.Active, "revoke": store.Revoked}[command]
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			if err := store.SetAgentStatus(ctx, pool, names[0], status); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%s is %s\n", names[0], status)
			return nil
		}
	case "import":
		wantNames, required = 0, []string{"config"}
		path := flags.String("config", "", "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			agents, err := formerAgents(*path)
			if err != nil {
				return err
			}
			added, err := store.ImportAgents(ctx, pool, agents)
			if err != nil {
				return err
			}
			for _, name := range added {
				fmt.Fprintf(stdout, "imported %s\n", name)
			}
			if len(added) == 0 {
				fmt.Fprintln(stdout, "nothing to import")
			}
			return nil
		}
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}

	var err error
	names, err = parse(flags, args[1:])
	missing := func(name string) bool { return flags.Lookup(name).Value.String() == "" }
	if err != nil || len(names) != wantNames || slices.ContainsFunc(append(required, "database"), missing) {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return administer(*file, stderr, func(ctx context.Context, pool *pgxpool.Pool) error {
		if err := store.CheckSchema(ctx, pool); err != nil {
			return err
		}
		return do(ctx, pool)
	})
}

// optional is an option that can be given empty, which differs from not given.
func optional(flags *flag.FlagSet, name string, into **string) {
	flags.Func(name, "", func(value string) error {
		*into = &value
		return nil
	})
}

func readPolicy(path string) (*capacity.Policy, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := capacity.ParsePolicy(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// printOpened says what a policy opens that only the configuration of a server knows: nothing here can
// tell a typing error from a name of that file.
func printOpened(w io.Writer, p *capacity.Policy) {
	fmt.Fprintf(w, "placements: %s\n", strings.Join(p.Opened(), ", "))
	for _, plan := range p.Foreign() {
		fmt.Fprintf(w, "%s is not a plan of a2p itself: it opens something only where a configuration offers it\n", plan)
	}
}

// formerAgents reads the agents of a configuration of a2p serve from before the registry. The
// rest of that file is not looked at: it may be of a server that has changed since.
func formerAgents(path string) ([]store.FormerAgent, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var config struct {
		Agents []jsontext.Value `json:"agents"`
	}
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(config.Agents) == 0 {
		return nil, fmt.Errorf("%s has no agents", path)
	}
	var agents []store.FormerAgent
	for _, value := range config.Agents {
		former := struct {
			Name        string `json:"name"`
			TokenSHA256 string `json:"token_sha256"`
			Profile     string `json:"profile"`
			capacity.Policy
		}{Policy: capacity.Policy{MaxOpenChanges: capacity.DefaultOpenChanges}}
		if err := json.Unmarshal(value, &former, json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		a := store.FormerAgent{Name: former.Name, Profile: former.Profile, Policy: &former.Policy}
		digest, err := hex.DecodeString(former.TokenSHA256)
		if err != nil || len(digest) != len(a.TokenSHA256) {
			return nil, fmt.Errorf("%s: agent %q: token_sha256 must have 64 hexadecimal digits", path, former.Name)
		}
		copy(a.TokenSHA256[:], digest)
		agents = append(agents, a)
	}
	return agents, nil
}

// printToken prints the token of an agent or of a reader, alone on stdout.
func printToken(whose, token string, stdout, stderr io.Writer) error {
	fmt.Fprintln(stderr, "its token follows, and cannot be shown again")
	if _, err := fmt.Fprintln(stdout, token); err != nil {
		return fmt.Errorf("the token is recorded but could not be printed: a2p %s rotate-token makes another", whose)
	}
	return nil
}

// printJSON prints one value per line.
func printJSON[T any](w io.Writer, values ...T) error {
	for _, v := range values {
		if err := json.MarshalWrite(w, v, json.Deterministic(true)); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	return nil
}

func printAgents(stdout io.Writer, agents []store.Agent) error {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATUS\tOWNER\tID\tPROFILE")
	for _, a := range agents {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.Name, a.Status, a.Owner, a.ID, a.Profile)
	}
	return w.Flush()
}

func printRecord(stdout io.Writer, r *store.AgentRecord) error {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "id\t%s\nname\t%s\nstatus\t%s\nowner\t%s\ndescription\t%s\nprofile\t%s\ncreated\t%s by %s\n",
		r.ID, r.Name, r.Status, r.Owner, r.Description, r.Profile, stamp(&r.CreatedAt), r.CreatedBy)
	fmt.Fprintln(w, "\nCREDENTIAL\tCREATED\tBY\tEXPIRES\tREVOKED\tLAST USED")
	for _, c := range r.Credentials {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, stamp(&c.CreatedAt), c.CreatedBy, stamp(c.ExpiresAt), stamp(c.RevokedAt), stamp(c.LastUsedAt))
	}
	fmt.Fprintln(w, "\nPOLICY\tCREATED\tBY\tDOCUMENT")
	for _, p := range r.Policies {
		document, err := json.Marshal(p.Document, json.Deterministic(true))
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", p.Version, stamp(&p.CreatedAt), p.CreatedBy, document)
	}
	fmt.Fprintln(w)
	printEvents(w, r.Events)
	return w.Flush()
}

func printEvents(w io.Writer, events []store.Event) {
	text := func(s *string) string {
		if s == nil {
			return "-"
		}
		return visible(*s)
	}
	fmt.Fprintln(w, "EVENT\tAT\tRECORDED BY\tACTOR\tTYPE\tREQUEST\tFROM\tTO\tDATA")
	for _, e := range events {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s %s\t%s\t%s\t%s\t%s\t%s\n", e.ID, stamp(&e.At), e.RecordedBy, e.ActorType, visible(e.ActorID), e.Type,
			text(e.RequestID), text(e.PreviousState), text(e.NewState), visible(string(e.Data)))
	}
}

// visible quotes what could look like another line or command a terminal: the server's role writes
// these texts, and may be in other hands.
func visible(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return strconv.Quote(s)
	}
	return s
}

func stamp(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}
