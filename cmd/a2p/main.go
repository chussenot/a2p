// Command a2p is, for now, the harness skeleton: it only reports its version.
// What the tool does is not specified yet; it will be, under openspec/, before
// any command is added here.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version is set at link time by the build and release tasks:
//
//	go build -ldflags "-X main.version=v1.2.3" ./cmd/a2p
//
// When it is left empty, resolveVersion falls back to the module version that
// `go install github.com/chussenot/a2p/cmd/a2p@vX.Y.Z` records in the binary.
var version string

const usage = `a2p: harness skeleton, no commands yet.

Usage:
  a2p version    Print the version and exit
  a2p --version  Same as version
  a2p --help     Print this help
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process: it takes the arguments after the program
// name and returns the exit code, so tests drive it directly.
// Exit codes: 0 success, 2 usage error.
func run(args []string, stdout, stderr io.Writer) int {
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
