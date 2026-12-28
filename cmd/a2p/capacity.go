package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/store"
)

// capacities is a2p capacity: an administrator reads what became of the Capacities, and releases one.
func capacities(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	flags, file := administratorFlags()
	var names []string // set once the options are parsed
	wantNames := 1
	var do func(context.Context, *pgxpool.Pool) error

	switch args[0] {
	case "list":
		wantNames = 0
		agent, all, asJSON := flags.String("agent", "", ""), flags.Bool("all", false, ""), flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			found, err := store.Capacities(ctx, pool, *agent, *all)
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(stdout, found...)
			}
			return printCapacities(stdout, found)
		}
	case "show":
		asJSON := flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			found, err := store.InspectCapacity(ctx, pool, names[0])
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return fmt.Errorf("there never was a Capacity %q", names[0])
			}
			if *asJSON {
				return printJSON(stdout, found...)
			}
			for i := range found {
				if err := printCapacity(stdout, &found[i]); err != nil {
					return err
				}
			}
			return nil
		}
	case "release":
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			request, err := store.ReleaseCapacity(ctx, pool, names[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "recorded %s, to release %s: a running server submits it as a merge request\n", request, names[0])
			fmt.Fprintln(stderr, "GitLab was not asked: if the file is not on main any more, the request ends as not_submitted")
			return nil
		}
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}

	var err error
	if names, err = parse(flags, args[1:]); err != nil || len(names) != wantNames || *file == "" {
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

// audit is a2p audit: an administrator reads the events.
func audit(args []string, stdout, stderr io.Writer) int {
	flags, file := administratorFlags()
	var f store.EventFilter
	flags.StringVar(&f.Agent, "agent", "", "")
	flags.StringVar(&f.Capacity, "capacity", "", "")
	flags.StringVar(&f.Request, "request", "", "")
	flags.StringVar(&f.Type, "type", "", "")
	flags.Func("since", "", func(value string) error {
		since, err := time.Parse(time.RFC3339, value)
		f.Since = &since
		return err
	})
	f.Limit = 100
	flags.Func("limit", "", func(value string) (err error) {
		if f.Limit, err = strconv.Atoi(value); err == nil && f.Limit < 1 {
			err = errors.New("less than 1")
		}
		return err
	})
	asJSON := flags.Bool("json", false, "")
	names, err := parse(flags, args)
	if err != nil || len(names) > 0 || *file == "" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return administer(*file, stderr, func(ctx context.Context, pool *pgxpool.Pool) error {
		if err := store.CheckSchema(ctx, pool); err != nil {
			return err
		}
		events, err := store.Events(ctx, pool, f)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(stdout, events...)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		printEvents(w, events)
		return w.Flush()
	})
}

func printCapacities(stdout io.Writer, all []store.CapacityRecord) error {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tAGENT\tPHASE\tREASON\tOBSERVED\tOPEN REQUEST\tENDED")
	for _, c := range all {
		observed := "never"
		if c.ObservedAt != nil {
			observed = c.Now.Sub(*c.ObservedAt).Round(time.Second).String() + " ago"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", visible(c.ID), c.Agent, dash(c.Phase), dash(c.Reason), observed, dash(c.OpenRequest), stamp(c.EndedAt))
	}
	return w.Flush()
}

func printCapacity(stdout io.Writer, c *store.CapacityRecord) error {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "id\t%s\nuid\t%s\nmodule\t%s, format %d\nplacement\t%s\nagent\t%s, %s, %s\nits owner\t%s\nphase\t%s, %s, since %s\nobserved\t%s\ncreated\t%s\nended\t%s\n",
		visible(c.ID), visible(c.UID), visible(c.Module), c.Format, visible(c.Placement), c.Agent, c.AgentID, c.AgentStatus, c.AgentOwner, dash(c.Phase), dash(c.Reason), stamp(c.PhaseSince),
		stamp(c.ObservedAt), stamp(&c.CreatedAt), stamp(c.EndedAt))
	fmt.Fprintln(w, "\nREQUEST\tAT\tBY\tACTION\tPARAMETERS\tPOLICY\tSTATUS\tREASON\tMERGE REQUEST\tDECIDED\tBY\tCOMMIT\tPIPELINE")
	for _, r := range c.Requests {
		parameters := ""
		if r.Parameters != nil {
			document, err := json.Marshal(r.Parameters, json.Deterministic(true))
			if err != nil {
				return err
			}
			parameters = string(document)
		}
		fmt.Fprintf(w, "%s\t%s\t%s %s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", visible(r.ID), stamp(&r.CreatedAt), r.ActorType, visible(r.ActorID), r.Action,
			dash(parameters), number(r.PolicyVersion), r.Status, dash(r.Reason), number(r.MergeRequest), stamp(r.DecidedAt), dash(r.DecidedBy),
			dash(r.MergedSHA), number(r.PipelineID))
	}
	fmt.Fprintln(w, "\nREQUEST\tEXECUTION\tCOMMIT\tBEGAN\tENDED\tPAGE")
	for _, r := range c.Requests {
		if r.RunID != "" {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", visible(r.ID), visible(r.RunID), dash(r.RunRevision), stamp(r.RunBeganAt), stamp(r.RunEndedAt), dash(r.RunURL))
		}
	}
	fmt.Fprintln(w)
	printEvents(w, c.Events)
	fmt.Fprintln(w)
	return w.Flush()
}

// dash is a text that can be empty, in a table.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return visible(s)
}

func number(n int) string {
	if n == 0 {
		return "-"
	}
	return strconv.Itoa(n)
}
