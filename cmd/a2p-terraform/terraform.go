package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// workspace is a directory in which Terraform runs for one Capacity. It has a configuration that this program
// wrote, and nothing of the repository of requests.
type workspace struct {
	dir       string
	providers string
	jobLimit  time.Duration
	lockWait  time.Duration
	log       io.Writer
	env       []string
}

// object is a member of a configuration in JSON.
type object = map[string]any

// write puts a configuration with its values and its lock file into the directory. Terraform evaluates what is
// in main.tf.json, so nothing of a request may be there; the values are in a file where it evaluates nothing.
func (w workspace) write(config, capacity object, lockFile string) error {
	config["variable"] = object{"capacity": object{"type": "any"}}
	for name, content := range map[string]object{"main.tf.json": config, "terraform.tfvars.json": {"capacity": capacity}} {
		text, err := json.Marshal(content)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(w.dir, name), text, 0o600); err != nil {
			return err
		}
	}
	lock, err := os.ReadFile(lockFile)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(w.dir, ".terraform.lock.hcl"), lock, 0o600)
}

// diagnostic is an error of Terraform.
type diagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	Address  string `json:"address"`
}

// trouble is what Terraform said when it failed. The message is the summary of the first error: a detail can
// quote a configuration, so it goes to the log of the job only. The ids of a request to AWS do too: they stand before
// the reason, which would no longer fit into a document.
type trouble struct{ said []diagnostic }

var requestIDs = regexp.MustCompile(`(RequestID|HostID): [^,]*, `)

func (t trouble) Error() string { return requestIDs.ReplaceAllString(t.said[0].Summary, "") }

func (t trouble) has(text string) bool {
	for _, d := range t.said {
		if strings.Contains(d.Summary+"\n"+d.Detail, text) {
			return true
		}
	}
	return false
}

// run starts Terraform and gives what it printed. With -json, that is a line for each event.
func (w workspace) run(ctx context.Context, args ...string) ([]byte, error) {
	var out, noise bytes.Buffer
	c := exec.CommandContext(ctx, "terraform", append([]string{"-chdir=" + w.dir}, args...)...)
	c.Stdout, c.Stderr = &out, &noise
	// Terraform ends what it began and gives back its lock when it is interrupted.
	c.Cancel, c.WaitDelay = func() error { return c.Process.Signal(os.Interrupt) }, time.Minute
	for _, variable := range os.Environ() {
		// A key among the variables of a project would come before the role of the job.
		if !slices.ContainsFunc([]string{"TF_", "AWS_", "GOOGLE_", "GCLOUD_", "CLOUDSDK_"}, func(prefix string) bool { return strings.HasPrefix(variable, prefix) }) {
			c.Env = append(c.Env, variable)
		}
	}
	c.Env = append(append(c.Env, "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1"), w.env...)
	err := c.Run()
	if err == nil {
		return out.Bytes(), nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("terraform %s was stopped", args[0])
	}
	var t trouble
	for event := range bytes.Lines(out.Bytes()) {
		var line struct {
			Diagnostic diagnostic `json:"diagnostic"`
		}
		if json.Unmarshal(event, &line) == nil && line.Diagnostic.Severity == "error" {
			t.said = append(t.said, line.Diagnostic)
		}
	}
	for _, d := range t.said {
		fmt.Fprintf(w.log, "Error: %s\n  %s\n  %s\n", d.Summary, d.Address, strings.ReplaceAll(d.Detail, "\n", "\n  "))
	}
	if t.said == nil { // a command without -json
		fmt.Fprintf(w.log, "%s%s", out.Bytes(), noise.Bytes())
		return nil, fmt.Errorf("terraform %s failed: %w", args[0], err)
	}
	return nil, t
}

func (w workspace) init(ctx context.Context) error {
	_, err := w.locked(ctx, nil, "init", "-json", "-plugin-dir="+w.providers, "-lockfile=readonly")
	return err
}

// planned is what this program reads of a plan.
type planned struct {
	Changes []struct {
		Address string `json:"address"`
		Mode    string `json:"mode"`
		Type    string `json:"type"`
		Name    string `json:"name"`
		Reason  string `json:"action_reason"`
		Change  struct {
			Actions []string `json:"actions"`
		} `json:"change"`
	} `json:"resource_changes"`
	Values struct {
		Outputs outputs `json:"outputs"`
	} `json:"planned_values"`
}

type outputs map[string]struct {
	Value json.RawMessage `json:"value"`
}

// read decodes an output, and leaves the value as it is when there is none.
func (o outputs) read(name string, into any) error {
	if o[name].Value == nil {
		return nil
	}
	if err := json.Unmarshal(o[name].Value, into); err != nil {
		return fmt.Errorf("the output %s of the root module is not what it should be: %w", name, err)
	}
	return nil
}

// plan compares the configuration with what exists and keeps the result in a file. It takes no lock and
// writes no state.
func (w workspace) plan(ctx context.Context, file string, args ...string) (p planned, err error) {
	if _, err := w.run(ctx, append([]string{"plan", "-json", "-lock=false", "-out=" + file}, args...)...); err != nil {
		return p, err
	}
	return p, w.show(ctx, &p, file)
}

func (w workspace) show(ctx context.Context, into any, args ...string) error {
	out, err := w.run(ctx, append([]string{"show", "-json"}, args...)...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, into)
}

// errStale says that the state is not the one that was planned with.
var errStale = errors.New("the state has changed since the plan")

func (w workspace) apply(ctx context.Context, file string, look func() error) error {
	_, err := w.locked(ctx, look, "apply", "-json", file)
	var t trouble
	if errors.As(err, &t) && t.has("Saved plan is stale") {
		return errStale
	}
	return err
}

// held is what Terraform says of a lock that somebody has.
var held = regexp.MustCompile(`(?s)Lock Info:.*?\bID:\s+(\S+).*?\bCreated:\s+([^\n]+)`)

// locked runs a command that takes the lock of the state. A lock that is older than a job can live is that of a
// job that was killed, and is given back; for another one it waits, and looks again at what was planned before it tries.
func (w workspace) locked(ctx context.Context, look func() error, args ...string) ([]byte, error) {
	var end time.Time
	for {
		out, err := w.run(ctx, args...)
		var t trouble
		if !errors.As(err, &t) {
			return out, err
		}
		var lock []string
		for _, d := range t.said {
			if lock == nil {
				lock = held.FindStringSubmatch(d.Detail)
			}
		}
		if end.IsZero() {
			end = time.Now().Add(w.lockWait)
		}
		if lock == nil || time.Now().After(end) {
			return out, err
		}
		if made, bad := time.Parse("2006-01-02 15:04:05.999999999 -0700 MST", strings.TrimSpace(lock[2])); bad == nil && time.Since(made) > w.jobLimit {
			fmt.Fprintf(w.log, "The lock %s of %s is older than %s: its job was killed. It is released.\n", lock[1], lock[2], w.jobLimit)
			_, err = w.run(ctx, "force-unlock", "-force", lock[1])
		}
		if err != nil { // also when another job has just given back that one
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(w.lockWait / 60):
			}
		}
		if look != nil {
			if err := look(); err != nil {
				return nil, err
			}
		}
	}
}
