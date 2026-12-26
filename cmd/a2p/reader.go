package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/store"
)

// reader is a2p reader: an administrator manages who reads the catalog. A token is alone on
// stdout, as an agent's is.
func reader(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	flags, file := administratorFlags()
	var names []string // set once the options are parsed
	wantNames, required := 1, []string{}
	var do func(context.Context, *pgxpool.Pool) error

	switch args[0] {
	case "create":
		wantNames, required = 0, []string{"name"}
		var r store.Reader
		flags.StringVar(&r.Name, "name", "", "")
		flags.StringVar(&r.Description, "description", "", "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			created, token, err := store.CreateReader(ctx, pool, r)
			if err != nil {
				return err
			}
			fmt.Fprintf(stderr, "created %s, %s\n", created.Name, created.ID)
			return printToken("reader", token, stdout, stderr)
		}
	case "list":
		wantNames = 0
		asJSON := flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			readers, err := store.Readers(ctx, pool)
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(stdout, readers...)
			}
			w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tSTATUS\tID")
			for _, r := range readers {
				fmt.Fprintf(w, "%s\t%s\t%s\n", r.Name, r.Status, r.ID)
			}
			return w.Flush()
		}
	case "inspect":
		asJSON := flags.Bool("json", false, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			record, err := store.InspectReader(ctx, pool, names[0])
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(stdout, record)
			}
			return printReader(stdout, record)
		}
	case "rotate-token":
		overlap := flags.Duration("overlap", 0, "")
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			token, err := store.RotateReaderToken(ctx, pool, names[0], *overlap)
			if err != nil {
				return err
			}
			return printToken("reader", token, stdout, stderr)
		}
	case "revoke":
		do = func(ctx context.Context, pool *pgxpool.Pool) error {
			if err := store.RevokeReader(ctx, pool, names[0]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%s is %s\n", names[0], store.Revoked)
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

// printReader prints what printRecord prints of an agent, without owner, profile, policies and
// last use.
func printReader(stdout io.Writer, r *store.ReaderRecord) error {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "id\t%s\nname\t%s\nstatus\t%s\ndescription\t%s\ncreated\t%s by %s\n",
		r.ID, r.Name, r.Status, r.Description, stamp(&r.CreatedAt), r.CreatedBy)
	fmt.Fprintln(w, "\nCREDENTIAL\tCREATED\tBY\tEXPIRES\tREVOKED")
	for _, c := range r.Credentials {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.ID, stamp(&c.CreatedAt), c.CreatedBy, stamp(c.ExpiresAt), stamp(c.RevokedAt))
	}
	fmt.Fprintln(w)
	printEvents(w, r.Events)
	return w.Flush()
}
