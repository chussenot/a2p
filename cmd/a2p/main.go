// Command a2p serves Capacity to agents, a2p serve, and keeps its database. See docs/reference/cli.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/server"
	"github.com/chussenot/a2p/internal/store"
)

// version is set at link time by the build and release tasks:
//
//	go build -ldflags "-X main.version=v1.2.3" ./cmd/a2p
//
// When it is left empty, resolveVersion falls back to the module version that
// `go install github.com/chussenot/a2p/cmd/a2p@vX.Y.Z` records in the binary.
var version string

const usage = `a2p: Capacity for agents, by merge request.

Usage:
  a2p serve --config <file>    Serve agents until SIGTERM or SIGINT
  a2p database migrate         Apply the missing migrations
  a2p database status          Print the schema's version and the number of records
  a2p capacity list [--agent <agent>] [--all] [--json]
                               Print the living Capacities, or with --all every one
  a2p capacity show <id> [--json]
                               Print every Capacity that had this id, its requests and its events
  a2p capacity release <id>    Record a release, which a running server submits as a merge request
  a2p audit [--agent <agent>] [--capacity <id>] [--request <request>] [--type <type>]
            [--since <time>] [--limit <number>] [--json]
                               Print the latest events, 100 unless told otherwise, the newest last.
                               A time is such as 2026-12-24T10:00:00Z
  a2p agent create --name <name> --owner <text> --profile <address> --policy <file>
                   [--description <text>]
                               Record an agent and print its token, once
  a2p agent list [--json]      Print every agent
  a2p agent inspect <agent> [--json]
                               Print an agent, its credentials, its policies and its events
  a2p agent update <agent> [--name <name>] [--owner <text>] [--description <text>]
                   [--profile <address>] [--policy <file>]
                               Change what is given
  a2p agent rotate-token <agent> [--overlap <duration>]
                               Print a new token, once, and end the former ones, at once or
                               after the overlap, such as 1h, of at most 168h
  a2p agent revoke-token <agent> <credential>
                               End one token at once
  a2p agent suspend <agent>    Refuse its requests until it is reactivated
  a2p agent reactivate <agent> Serve a suspended agent again, with the same tokens
  a2p agent revoke <agent>     Refuse its requests for ever and end its tokens
  a2p agent import --config <file>
                               Record the agents of a former configuration of a2p serve
  a2p reader create --name <name> [--description <text>]
                               Record a reader of the catalog and print its token, once
  a2p reader list [--json]     Print every reader
  a2p reader inspect <reader> [--json]
                               Print a reader, its credentials and its events
  a2p reader rotate-token <reader> [--overlap <duration>]
                               Print a new token, once, and end the former ones, as for an agent
  a2p reader revoke <reader>   Refuse its requests for ever and end its tokens
  a2p registry import --config <file> [--agent <name>=<id>]... [--apply]
                               Print what GitLab has and the registry lacks, for the server of
                               this configuration, and record it with --apply. --agent says
                               whose former records are that have a name and no id
  a2p version                  Print the version and exit
  a2p --version                Same as version
  a2p --help                   Print this help

An <agent> or a <reader> is a name or an id. All commands but serve, version and help also need
--database <file>, or the variable A2P_DATABASE_URL_FILE: the file has an administrator's
connection string.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process: it takes the arguments after the program
// name and returns the exit code, so tests drive it directly.
// Exit codes: 0 success, 1 the server or the command failed, 2 usage error.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "serve" {
		return serve(args[1:], stderr)
	}
	if len(args) > 0 && args[0] == "database" {
		return database(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "agent" {
		return agent(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "reader" {
		return reader(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "capacity" {
		return capacities(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "audit" {
		return audit(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "registry" {
		return registry(args[1:], stdout, stderr)
	}
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "a2p %s\n", resolveVersion(version, debug.ReadBuildInfo))
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "a2p: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func serve(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "")
	if err := flags.Parse(args); err != nil || *path == "" || flags.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveFrom(ctx, *path, stderr); err != nil {
		fmt.Fprintf(stderr, "a2p: %v\n", err)
		return 1
	}
	return 0
}

func serveFrom(ctx context.Context, path string, logs io.Writer) error {
	config, err := server.LoadConfig(path)
	if err != nil {
		return err
	}
	registry, err := modules(config, nil, nil) // for what they say of themselves
	if err != nil {
		return err
	}
	pool, err := store.Open(ctx, config.Database.URLFile, registry.Sources)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.CheckSchema(ctx, pool); err != nil {
		return err
	}
	if err := checkCapacities(ctx, pool, registry); err != nil {
		return err
	}
	project := config.Project()
	cluster, err := config.Cluster()
	if err != nil {
		return err
	}
	if registry, err = modules(config, project, cluster); err != nil {
		return err
	}
	return server.New(config, project, cluster, registry, pool, logs).Run(ctx)
}

// checkCapacities refuses a program that lacks the module or the format of a Capacity that lives, or whose
// configuration lacks its placement: it could neither show nor release it. It also refuses a configuration
// that gives the name of a placement to another place.
func checkCapacities(ctx context.Context, pool *pgxpool.Pool, modules *runplane.Registry) error {
	ways := modules.Ways()
	unread, err := store.Unreadable(ctx, pool, ways)
	if err != nil {
		return err
	}
	lacking := map[string]int{}
	for _, u := range unread {
		if u.Format > ways.Formats[u.Module] {
			lacking[fmt.Sprintf("need the module %s and its format %d, which this program does not have", u.Module, u.Format)] += u.Capacities
		}
		if !slices.Contains(ways.Placements, u.Placement) {
			lacking[fmt.Sprintf("are in the placement %s, which the configuration does not have", u.Placement)] += u.Capacities
		}
	}
	faults := []error{store.CheckPlacements(ctx, pool, modules.Placements)}
	for _, what := range slices.Sorted(maps.Keys(lacking)) {
		faults = append(faults, fmt.Errorf("living Capacities that %s: %d", what, lacking[what]))
	}
	return errors.Join(faults...)
}

func database(args []string, stdout, stderr io.Writer) int {
	var command func(context.Context, *pgxpool.Pool, io.Writer) error
	if len(args) > 0 {
		switch args[0] {
		case "migrate":
			command = migrate
		case "status":
			command = status
		}
	}
	if command == nil {
		fmt.Fprint(stderr, usage)
		return 2
	}
	flags, file := administratorFlags()
	names, err := parse(flags, args[1:])
	if err != nil || *file == "" || len(names) > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return administer(*file, stderr, func(ctx context.Context, pool *pgxpool.Pool) error {
		return command(ctx, pool, stdout)
	})
}

// registry is a2p registry import. What was not taken goes to stderr, and is no failure: running
// it again would not change that.
func registry(args []string, stdout, stderr io.Writer) int {
	flags, file := administratorFlags()
	path, apply := flags.String("config", "", ""), flags.Bool("apply", false, "")
	named := map[string]string{}
	flags.Func("agent", "", func(value string) error {
		name, id, ok := strings.Cut(value, "=")
		if _, twice := named[name]; !ok || twice {
			return errors.New("not a name and an id, or given twice")
		}
		named[name] = id
		return nil
	})
	names, err := parse(flags, args)
	if err != nil || *file == "" || *path == "" || !slices.Equal(names, []string{"import"}) {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return administer(*file, stderr, func(ctx context.Context, pool *pgxpool.Pool) error {
		config, err := server.LoadConfig(*path)
		if err != nil {
			return err
		}
		if err := store.CheckSchema(ctx, pool); err != nil {
			return err
		}
		project := config.Project()
		modules, err := modules(config, project, nil) // nothing is observed
		if err != nil {
			return err
		}
		if err := checkCapacities(ctx, pool, modules); err != nil {
			return err
		}
		taken, err := server.Import(ctx, config, project, modules, pool, named, *apply)
		if err != nil {
			return err
		}
		for _, line := range taken.Left {
			fmt.Fprintf(stderr, "not as in GitLab: %s\n", visible(line))
		}
		for _, line := range taken.Recorded {
			fmt.Fprintln(stdout, visible(line))
		}
		switch {
		case len(taken.Recorded) == 0:
			fmt.Fprintln(stdout, "nothing to record")
		case *apply:
			fmt.Fprintln(stdout, "recorded")
		default:
			fmt.Fprintln(stdout, "nothing was recorded: --apply does it")
		}
		return nil
	})
}

// administratorFlags has the option of every command of an administrator.
func administratorFlags() (*flag.FlagSet, *string) {
	flags := flag.NewFlagSet("a2p", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags, flags.String("database", os.Getenv("A2P_DATABASE_URL_FILE"), "")
}

// parse returns what is not an option. Options may come after it, where flag would stop.
func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var names []string
	for {
		if err := flags.Parse(args); err != nil || flags.NArg() == 0 {
			return names, err
		}
		names, args = append(names, flags.Arg(0)), flags.Args()[1:]
	}
}

// administer runs f as the administrator of the connection string in file.
func administer(file string, stderr io.Writer, f func(context.Context, *pgxpool.Pool) error) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := func() error {
		registry, err := modules(&server.Config{}, nil, nil) // for what they say of themselves
		if err != nil {
			return err
		}
		pool, err := store.OpenAdmin(ctx, file, registry.Sources)
		if err != nil {
			return err
		}
		defer pool.Close()
		return f(ctx, pool)
	}()
	if err != nil {
		fmt.Fprintf(stderr, "a2p: %v\n", err)
		return 1
	}
	return 0
}

func migrate(ctx context.Context, pool *pgxpool.Pool, stdout io.Writer) error {
	applied, err := store.Migrate(ctx, pool)
	for _, name := range applied {
		fmt.Fprintf(stdout, "applied %s\n", name)
	}
	if err == nil && len(applied) == 0 {
		fmt.Fprintln(stdout, "nothing to apply")
	}
	return err
}

func status(ctx context.Context, pool *pgxpool.Pool, stdout io.Writer) error {
	s, err := store.ReadStatus(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "schema version %d, this program needs %d\n", s.Version, s.Program)
	for _, name := range s.Missing {
		fmt.Fprintf(stdout, "missing %s\n", name)
	}
	for _, t := range s.Tables {
		fmt.Fprintf(stdout, "%s: %d records\n", t.Name, t.Records)
	}
	return store.CheckSchema(ctx, pool)
}

// resolveVersion prefers the link-time version, then the module version of a
// `go install`ed binary, then "dev" for a plain `go build` or `go run`.
func resolveVersion(linked string, buildInfo func() (*debug.BuildInfo, bool)) string {
	if linked != "" {
		return linked
	}
	if info, ok := buildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
