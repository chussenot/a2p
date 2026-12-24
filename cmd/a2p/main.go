// Command a2p serves Capacity to agents: a2p serve. See docs/reference/cli.md.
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

	"github.com/chussenot/a2p/internal/server"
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
  a2p serve --config <file>  Serve agents until SIGTERM or SIGINT
  a2p version                Print the version and exit
  a2p --version              Same as version
  a2p --help                 Print this help
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process: it takes the arguments after the program
// name and returns the exit code, so tests drive it directly.
// Exit codes: 0 success, 1 the server failed, 2 usage error.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "serve" {
		return serve(args[1:], stderr)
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
