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
	"math/rand/v2"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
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
	f.StringVar(&j.evidence, "evidence", "evidence", "the directory for the documents, which is emptied first")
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
	// Before GitLab ends the job, which then has no documents and leaves the lock of a state.
	ctx, stop := context.WithTimeout(ctx, j.jobLimit*9/10)
	defer stop()
	if err := j.start(ctx, *place, *before, *commit, *shard); err != nil {
		fmt.Fprintf(out, "\na2p-terraform: %v\n", err)
		return 1
	}
	return 0
}

func (j *job) start(ctx context.Context, place, before, commit, shard string) (err error) {
	// It can be in the repository, and what is in it is published as the word of this job, whatever ends it.
	if err := os.RemoveAll(j.evidence); err != nil {
		return err
	}
	if err := capacity.DecodeStrict([]byte(place), &j.place); err != nil || j.placement == "" || j.place.Provider == "" {
		return errors.Join(errors.New("the job does not say which placement it has, and where that is"), err)
	}
	j.module = terraform.Module(j.place.Provider)
	j.directory = terraform.Directory(j.module, j.placement)
	token := os.Getenv("A2P_ID_TOKEN")
	j.identity(token)
	end, err := j.session(token, os.Getenv("CI_PIPELINE_ID"))
	defer end()
	if err != nil {
		return err
	}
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
			return fmt.Errorf("the job was stopped after %d of %d", done, len(uids))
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

// named notes the id that a file of main has. One that was removed when nobody could read it any more had those of before.
func (j *job) named(uids *[]string, path string) error {
	for _, e := range j.tree.entries {
		if e.path == path {
			if !add(uids, e.content) {
				return fmt.Errorf("%s has no uid", path)
			}
			return nil
		}
	}
	found := false
	for _, c := range j.history {
		found = c.path == path && add(uids, c.before.content) || found
	}
	if !found && strings.HasSuffix(path, ".json") {
		return fmt.Errorf("%s was removed, and never had a uid", path)
	}
	return nil
}

// pushed are the Capacities whose files a push changed, each to be handled as it is on the newest main.
func (j *job) pushed(ctx context.Context, before, commit string) (uids []string, faults, err error) {
	dir := j.directory
	if strings.Trim(before, "0") == "" {
		for _, e := range j.tree.entries {
			if strings.HasPrefix(e.path, dir) && !add(&uids, e.content) {
				faults = errors.Join(faults, fmt.Errorf("%s has no uid", e.path))
			}
		}
		return uids, faults, nil
	}
	changes, err := j.repo.changes(ctx, "diff", "--no-renames", "--raw", "--no-abbrev", "-z", before, commit, "--", dir)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range changes {
		add(&uids, c.before.content)
		add(&uids, c.after.content)
		faults = errors.Join(faults, j.named(&uids, c.path))
	}
	return uids, faults, nil
}

// scheduled are the Capacities of main, for refresh, and those that were on main and are not any more, for finish.
func (j *job) scheduled(part, parts int) (uids []string) {
	dir := j.directory
	var there, gone []string
	for _, e := range j.tree.entries {
		if strings.HasPrefix(e.path, dir) {
			add(&there, e.content)
		}
	}
	for _, c := range j.history {
		if strings.HasPrefix(c.path, dir) {
			add(&gone, c.before.content)
		}
	}
	all := there
	if j.command == "finish" {
		all = slices.DeleteFunc(gone, func(uid string) bool { return slices.Contains(there, uid) })
		// Those that do not end can take the time of the job, and are not to be the first ones every day.
		rand.Shuffle(len(all), func(a, b int) { all[a], all[b] = all[b], all[a] })
	}
	return slices.DeleteFunc(all, func(uid string) bool { return terraform.Shard(uid, parts) != part })
}

// proposed makes main as git will merge the request into it, and gives the Capacities that this changes.
func (j *job) proposed(ctx context.Context, commit string) (uids []string, faults, err error) {
	// Only a branch with merges can have, now or once main moved, several bases with it. Its merge can then remove a file
	// although no commit and no diff that GitLab shows does.
	merges, err := j.repo.git(ctx, "", "rev-list", "--merges", j.tree.commit+".."+commit)
	if err != nil {
		return nil, nil, err
	}
	if len(merges) > 0 {
		faults = errors.New("the branch has merges, and GitLab does not show all that merging it does: rebase it on main")
	}
	out, err := j.repo.git(ctx, "", "merge-tree", "--write-tree", "--no-messages", j.tree.commit, commit)
	if err != nil {
		return nil, nil, fmt.Errorf("it cannot be merged: %w", err)
	}
	merged := strings.TrimSpace(string(out))
	step, err := j.repo.changes(ctx, "diff", "--no-renames", "--raw", "--no-abbrev", "-z", j.tree.commit, merged, "--", requests)
	if err != nil {
		return nil, nil, err
	}
	changed, err := j.repo.changed(ctx, j.tree.commit, merged, ".")
	if err != nil {
		return nil, nil, err
	}
	after, err := j.repo.tree(ctx, merged)
	if err != nil {
		return nil, nil, err
	}
	foreign, err := after.foreign(ctx, j.repo, merged, changed)
	if err != nil {
		return nil, nil, err
	}
	after.commit = j.tree.commit
	j.tree, j.history = after, append(step, j.history...)
	for _, c := range step {
		if strings.HasPrefix(c.path, j.directory) {
			add(&uids, c.before.content)
			faults = errors.Join(faults, j.named(&uids, c.path))
		}
	}
	return uids, errors.Join(faults, after.twice(changed), foreign), nil
}

// identity notes what a cloud would read in the token of the job, for whoever writes its trust: never the token.
func (j *job) identity(token string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return
	}
	var claims struct {
		Audience any    `json:"aud"`
		Subject  string `json:"sub"`
	}
	text, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err == nil && json.Unmarshal(text, &claims) == nil {
		fmt.Fprintf(j.log, "identity: audience %v, subject %s\n", claims.Audience, claims.Subject)
	}
}

// session tells Terraform how to be the role of the placement in its cloud: the backend and the provider both exchange
// the token of the job for a session of an hour, and nothing that lives longer exists.
func (j *job) session(token, pipeline string) (end func(), err error) {
	end = func() {}
	if j.place.Provider == "kubernetes" {
		return end, nil
	}
	command := "apply"
	if j.looks() {
		command = "plan"
	}
	role, ours := j.place.Roles[command], false
	switch j.place.Provider {
	case "aws":
		ours = strings.HasPrefix(role, "arn:aws:iam::"+j.place.Account+":role/")
	case "gcp":
		ours = strings.HasSuffix(role, "@"+j.place.Account+".iam.gserviceaccount.com") && serviceAccount.MatchString(role)
	default:
		return end, fmt.Errorf("the placement %s is in %q, which this program does not know", j.placement, j.place.Provider)
	}
	switch {
	case !ours:
		return end, fmt.Errorf("the placement %s names no role of its account for %s", j.placement, command)
	case token == "" || pipeline == "":
		return end, errors.New("the job has no identity token, or no pipeline")
	case j.place.Provider == "gcp" && !federation.MatchString(j.place.Federation):
		return end, fmt.Errorf("the placement %s does not say by which provider of a pool Google Cloud knows the job", j.placement)
	}
	dir, err := os.MkdirTemp("", "identity-") // for this user only
	if err != nil {
		return end, err
	}
	end = func() { _ = os.RemoveAll(dir) }
	file := filepath.Join(dir, "token")
	if err := os.WriteFile(file, []byte(token), 0o600); err != nil {
		return end, err
	}
	if j.place.Provider == "aws" {
		// The name leads from the audit log of the account to the pipeline.
		j.env = []string{"AWS_ROLE_ARN=" + role, "AWS_WEB_IDENTITY_TOKEN_FILE=" + file, "AWS_ROLE_SESSION_NAME=a2p-" + pipeline + "-" + j.command}
		return end, nil
	}
	// How to exchange it, without a secret. The audit log of the project has the subject of the token.
	exchange, err := json.Marshal(object{
		"type": "external_account", "audience": j.place.Federation, "subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":                         "https://sts.googleapis.com/v1/token",
		"service_account_impersonation_url": "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/" + role + ":generateAccessToken",
		"credential_source":                 object{"file": file},
	})
	credentials := filepath.Join(dir, "credentials.json")
	j.env = []string{"GOOGLE_APPLICATION_CREDENTIALS=" + credentials}
	return end, errors.Join(err, os.WriteFile(credentials, exchange, 0o600))
}

var (
	serviceAccount = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z][a-z0-9-]{4,28}[a-z0-9]\.iam\.gserviceaccount\.com$`)
	federation     = regexp.MustCompile(`^//iam\.googleapis\.com/projects/[0-9]+/locations/global/workloadIdentityPools/[a-z0-9-]+/providers/[a-z0-9-]+$`)
)

const inCluster = "/var/run/secrets/kubernetes.io/serviceaccount/"

// secretExists asks the cluster in which the job runs.
func secretExists(ctx context.Context, namespace, name string) (bool, error) {
	c, err := kube.New("", "https://"+net.JoinHostPort(os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")), inCluster+"ca.crt", inCluster+"token")
	if err != nil {
		return false, err
	}
	var ignored json.RawMessage
	return c.Get(ctx, "/api/v1/namespaces/"+namespace+"/secrets/"+name, &ignored)
}
