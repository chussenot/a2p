// Command a2p serves Capacity to agents, a2p serve, and keeps its database. See docs/reference/cli.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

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
  a2p serve --config <file>            Serve agents until SIGTERM or SIGINT
  a2p database migrate --database <file>
                                       Apply the missing migrations
  a2p database status --database <file>
                                       Print the schema's version and the number of records
  a2p version                          Print the version and exit
  a2p --version                        Same as version
  a2p --help                           Print this help

The file of --database has an administrator's connection string.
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
	config, err := server.LoadConfig(*path)
	if err == nil {
		var s *server.Server
		if s, err = server.New(config, stderr); err == nil {
			err = s.Run(ctx)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "a2p: %v\n", err)
		return 1
	}
	return 0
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
	flags := flag.NewFlagSet("database", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("database", "", "")
	if err := flags.Parse(args[1:]); err != nil || *path == "" || flags.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.OpenAdmin(ctx, *path)
	if err == nil {
		defer pool.Close()
		err = command(ctx, pool, stdout)
	}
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
