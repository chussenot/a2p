// Command a2p-terraform runs Terraform for each Capacity by itself, in the jobs of the project of requests
// (ADR-0020). It reads JSON files of that project and nothing else of it.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

const usage = `a2p-terraform: Terraform for each Capacity, in the jobs of the project of requests.

Usage:
  a2p-terraform plan --commit <commit>
                             Print what a merge request changes
  a2p-terraform apply --before <commit> --commit <commit>
                             Bring what a push changed to the newest main. Without a former commit, or with
                             one of zeros, everything
  a2p-terraform finish       Go on with every release that has not ended
  a2p-terraform refresh      Compare what exists with main, and change nothing

Each needs --placement and --place.

Flags:
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out io.Writer) int {
	j := &job{log: out, stateExists: secretExists}
	if len(args) > 0 {
		j.command, args = args[0], args[1:]
	}
	f := flag.NewFlagSet("a2p-terraform", flag.ContinueOnError)
	f.SetOutput(out)
	f.Usage = func() {
		fmt.Fprint(out, usage)
		f.PrintDefaults()
	}
	f.StringVar(&j.placement, "placement", "", "the placement of the job")
	place := f.String("place", "", "where the placement is, in JSON")
	f.StringVar(&j.modules, "modules", "/modules", "the directory of the root modules")
	f.StringVar(&j.providers, "providers", "/providers", "the directory of Terraform's providers")
	f.StringVar(&j.evidence, "evidence", "evidence", "the directory for the documents")
	f.StringVar(&j.repo.dir, "repository", ".", "the clone of the project of requests, with its whole history")
	before := f.String("before", "", "the commit before the push")
	commit := f.String("commit", "", "the commit of the pipeline")
	shard := f.String("shard", "1/1", "which part of the Capacities finish and refresh handle")
	f.DurationVar(&j.jobLimit, "job-limit", time.Hour, "how long a job can live: an older lock is that of a job that was killed")
	f.DurationVar(&j.lockWait, "lock-timeout", 10*time.Minute, "how long to wait for the lock of another job")
	if err := f.Parse(args); err != nil || f.NArg() > 0 || !slices.Contains([]string{"plan", "apply", "finish", "refresh"}, j.command) {
		f.Usage()
		return 2
	}
	if err := j.start(ctx, *place, *before, *commit, *shard); err != nil {
		fmt.Fprintf(out, "\na2p-terraform: %v\n", err)
		return 1
	}
	return 0
}

func (j *job) start(ctx context.Context, place, before, commit, shard string) (err error) {
	if err := capacity.DecodeStrict([]byte(place), &j.place); err != nil || j.placement == "" || j.place.Provider == "" {
		return errors.Join(errors.New("the job does not say which placement it has, and where that is"), err)
	}
	j.identity(os.Getenv("A2P_ID_TOKEN"))
	for _, dir := range []*string{&j.modules, &j.providers} {
		if *dir, err = filepath.Abs(*dir); err != nil {
			return err
		}
	}
	part, parts := 0, 0
	if n, err := fmt.Sscanf(shard, "%d/%d", &part, &parts); n != 2 || err != nil || part < 1 || part > parts {
		return fmt.Errorf("the shard %q is not such as 1/4", shard)
	}
	if err := j.fetch(ctx); err != nil {
		return err
	}
	var uids []string
	var faults error
	switch j.command {
	case "plan":
		uids, faults, err = j.proposed(ctx, commit)
	case "apply":
		uids, faults, err = j.pushed(ctx, before, commit)
	default:
		uids = j.scheduled(part, parts)
	}
	if err != nil {
		return err
	}
	done := 0
	for _, uid := range uids {
		err := j.handle(ctx, uid)
		if ctx.Err() != nil {
			return errors.New("the job was stopped")
		}
		if err == nil {
			done++
		} else {
			faults = errors.Join(faults, fmt.Errorf("%s: %w", uid, err))
		}
	}
	fmt.Fprintf(j.log, "\n%s: %d of %d\n", j.command, done, len(uids))
	if j.command == "finish" && faults != nil {
		// One full bucket is no fault of the others: the documents say it, and the next schedule tries again.
		fmt.Fprintf(j.log, "Not ended yet:\n%v\n", faults)
		return nil
	}
	return faults
}

// add notes an id that a file has, once. A file of main without one can only be refused.
func add(uids *[]string, content []byte) bool {
	uid := uidOf(content)
	if !terraform.IsUID(uid) {
		return false
	}
	if !slices.Contains(*uids, uid) {
		*uids = append(*uids, uid)
	}
	return true
}

// pushed are the Capacities whose files a push changed, each to be handled as it is on the newest main.
func (j *job) pushed(ctx context.Context, before, commit string) (uids []string, faults, err error) {
	dir := terraform.Directory(j.placement)
	if strings.Trim(before, "0") == "" {
		for _, e := range j.tree.entries {
			if strings.HasPrefix(e.path, dir) && !add(&uids, e.content) {
				faults = errors.Join(faults, fmt.Errorf("%s has no uid", e.path))
			}
		}
		return uids, faults, nil
	}
	changed, err := j.repo.changed(ctx, before, commit, dir)
	if err != nil {
		return nil, nil, err
	}
	var objects []string
	for _, file := range changed {
		objects = append(objects, before+":"+file, commit+":"+file, j.tree.commit+":"+file)
	}
	contents, err := j.repo.contents(ctx, objects)
	if err != nil {
		return nil, nil, err
	}
	for _, object := range objects {
		content, there := contents[object]
		if there && !add(&uids, content) && strings.HasPrefix(object, j.tree.commit) {
			faults = errors.Join(faults, fmt.Errorf("%s has no uid", object))
		}
	}
	return uids, faults, nil
}

// scheduled are the Capacities of main, for refresh, and those that were on main, for finish.
func (j *job) scheduled(part, parts int) (uids []string) {
	dir := terraform.Directory(j.placement)
	var there, gone []string
	for _, e := range j.tree.entries {
		if strings.HasPrefix(e.path, dir) {
			add(&there, e.content)
		}
	}
	for _, r := range j.removals {
		if strings.HasPrefix(r.path, dir) {
			add(&gone, r.content)
		}
	}
	all := there
	if j.command == "finish" {
		all = slices.DeleteFunc(gone, func(uid string) bool { return slices.Contains(there, uid) })
	}
	return slices.DeleteFunc(all, func(uid string) bool { return terraform.Shard(uid, parts) != part })
}

// proposed makes main as it will be once the merge request is merged, and gives the Capacities that it changes.
func (j *job) proposed(ctx context.Context, commit string) (uids []string, faults, err error) {
	base, err := j.repo.git(ctx, "", "merge-base", j.tree.commit, commit)
	if err != nil {
		return nil, nil, err
	}
	changed, err := j.repo.changed(ctx, strings.TrimSpace(string(base)), commit, ".")
	if err != nil {
		return nil, nil, err
	}
	branch, err := j.repo.tree(ctx, commit)
	if err != nil {
		return nil, nil, err
	}
	dir := terraform.Directory(j.placement)
	merged := tree{commit: j.tree.commit}
	var removed []removal
	for _, e := range j.tree.entries {
		switch {
		case !slices.Contains(changed, e.path):
			merged.entries = append(merged.entries, e)
			continue
		case !slices.ContainsFunc(branch.entries, func(b entry) bool { return b.path == e.path }):
			removed = append(removed, removal{e.path, e.content})
		}
		if strings.HasPrefix(e.path, dir) {
			add(&uids, e.content)
		}
	}
	for _, e := range branch.entries {
		if !slices.Contains(changed, e.path) {
			continue
		}
		merged.entries = append(merged.entries, e)
		if strings.HasPrefix(e.path, dir) && !add(&uids, e.content) {
			faults = errors.Join(faults, fmt.Errorf("%s has no uid", e.path))
		}
	}
	j.tree, j.removals = merged, append(removed, j.removals...)
	return uids, errors.Join(faults, merged.twice(changed)), nil
}

// identity notes what a cloud would read in the token of the job, for whoever writes its trust: never the token.
func (j *job) identity(token string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return
	}
	var claims struct {
		Audience  any    `json:"aud"`
		Project   string `json:"job_project_id"`
		Protected string `json:"ref_protected"`
	}
	text, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err == nil && json.Unmarshal(text, &claims) == nil {
		fmt.Fprintf(j.log, "identity: audience %v, job_project_id %s, ref_protected %s\n", claims.Audience, claims.Project, claims.Protected)
	}
}

const inCluster = "/var/run/secrets/kubernetes.io/serviceaccount/"

// secretExists asks the cluster in which the job runs.
func secretExists(ctx context.Context, namespace, name string) (bool, error) {
	c, err := kube.New("https://"+net.JoinHostPort(os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")), inCluster+"ca.crt", inCluster+"token")
	if err != nil {
		return false, err
	}
	var ignored json.RawMessage
	return c.Get(ctx, "/api/v1/namespaces/"+namespace+"/secrets/"+name, &ignored)
}
