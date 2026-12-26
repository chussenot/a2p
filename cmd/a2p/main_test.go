package main

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "version", args: []string{"version"}, wantCode: 0, wantStdout: "a2p "},
		{name: "--version", args: []string{"--version"}, wantCode: 0, wantStdout: "a2p "},
		{name: "help", args: []string{"--help"}, wantCode: 0, wantStdout: "Usage:"},
		{name: "no arguments", args: nil, wantCode: 2, wantStderr: "Usage:"},
		{name: "unknown command", args: []string{"frobnicate"}, wantCode: 2, wantStderr: `unknown command "frobnicate"`},
		{name: "serve without --config", args: []string{"serve"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "serve with another option", args: []string{"serve", "--port", "1"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "serve without its file", args: []string{"serve", "--config", "absent.json"}, wantCode: 1, wantStderr: "a2p: open absent.json"},
		{name: "database without a command", args: []string{"database"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "database with another command", args: []string{"database", "drop", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "database without --database", args: []string{"database", "migrate"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "database without its file", args: []string{"database", "status", "--database", "absent.url"}, wantCode: 1, wantStderr: "a2p: open absent.url"},
		{name: "agent without a command", args: []string{"agent"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "agent with another command", args: []string{"agent", "delete", "alice", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "agent without its name", args: []string{"agent", "suspend", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "agent without --database", args: []string{"agent", "list"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "agent without a required option", args: []string{"agent", "create", "--name", "alice", "--owner", "x", "--policy", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "options after the agent", args: []string{"agent", "suspend", "alice", "--database", "absent.url"}, wantCode: 1, wantStderr: "a2p: open absent.url"},
		{name: "reader without a command", args: []string{"reader"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "reader with another command", args: []string{"reader", "update", "backstage", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "reader without its name", args: []string{"reader", "revoke", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "reader created without a name", args: []string{"reader", "create", "--description", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "reader created with an owner", args: []string{"reader", "create", "--name", "x", "--owner", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "reader without --database", args: []string{"reader", "list"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "options after the reader", args: []string{"reader", "rotate-token", "backstage", "--overlap", "1h", "--database", "absent.url"}, wantCode: 1, wantStderr: "a2p: open absent.url"},
		{name: "capacity without a command", args: []string{"capacity", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "capacity with another command", args: []string{"capacity", "delete", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "capacity without its id", args: []string{"capacity", "show", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "capacity with two ids", args: []string{"capacity", "release", "x", "y", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "capacity list with an id", args: []string{"capacity", "list", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "audit with an argument", args: []string{"audit", "x", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "audit with a date", args: []string{"audit", "--since", "2026-12-24", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "audit without a limit", args: []string{"audit", "--limit", "0", "--database", "x"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "capacity without --database", args: []string{"capacity", "list"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "audit without --database", args: []string{"audit"}, wantCode: 2, wantStderr: "Usage:"},
		{name: "too many arguments", args: []string{"version", "extra"}, wantCode: 2, wantStderr: "Usage:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, &stdout, &stderr); got != tt.wantCode {
				t.Errorf("exit code = %d, want %d", got, tt.wantCode)
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
			if tt.wantStdout == "" && stdout.Len() != 0 {
				t.Errorf("stdout = %q, want it empty", stdout.String())
			}
			if tt.wantStderr == "" && stderr.Len() != 0 {
				t.Errorf("stderr = %q, want it empty", stderr.String())
			}
		})
	}
}

func TestResolveVersion(t *testing.T) {
	withModule := func(v string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: v}}, true
		}
	}
	noBuildInfo := func() (*debug.BuildInfo, bool) { return nil, false }

	tests := []struct {
		name      string
		linked    string
		buildInfo func() (*debug.BuildInfo, bool)
		want      string
	}{
		{name: "link-time version wins", linked: "v1.2.3", buildInfo: withModule("v9.9.9"), want: "v1.2.3"},
		{name: "go install module version", buildInfo: withModule("v0.4.0"), want: "v0.4.0"},
		{name: "local build reports devel", buildInfo: withModule("(devel)"), want: "dev"},
		{name: "no build info", buildInfo: noBuildInfo, want: "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveVersion(tt.linked, tt.buildInfo); got != tt.want {
				t.Errorf("resolveVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
