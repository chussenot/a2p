package crossplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
)

const (
	nameOfGCP = "crossplane-gcp"
	recovery  = "soft_delete_days"
)

// gcp makes what is in a project of Google Cloud.
type gcp struct{ cloud }

// NewGCP is the module for what is made in a project of Google Cloud.
func NewGCP(c runplane.Commits) runplane.Module {
	return gcp{cloud{c, nameOfGCP, "gcp", "Google Cloud", map[string][2]int{expiry: {1, 365}, recovery: {7, 90}}, func(l runplane.Look) []string {
		p, _ := projectOf(l.Settings)
		return []string{l.Placement.Name, l.Placement.Account, p.Number}
	}}}
}

// ofArgoCD is what a placement says to every module whose charts Argo CD installs.
type ofArgoCD struct {
	Project    string `json:"project"`
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
}

// project is what a placement says to this module: where the charts are, and what its project of Google Cloud is known by.
type project struct {
	ofArgoCD
	Audience string `json:"audience"` // for the pods of an access, and names the pool that knows them
	Number   string `json:"number"`   // which is all that a bucket says of its project
}

func projectOf(s *capacity.Settings) (p project, err error) {
	if s == nil || s.Placement == nil {
		return p, errors.New("nothing says the project of the placement")
	}
	return p, capacity.DecodeStrict(s.Placement, &p)
}

var numberPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func (p project) check() (faults []error) {
	if !runplane.IsAudienceOnGCP(p.Audience) {
		faults = append(faults, fmt.Errorf("audience names no pool for pods: %q", p.Audience))
	}
	if !numberPattern.MatchString(p.Number) {
		faults = append(faults, fmt.Errorf("number must be the number of the project of Google Cloud, in quotes: %q", p.Number))
	}
	return faults
}

func (m gcp) CheckOffering(o capacity.Offering, places []capacity.Placement) []error {
	faults := m.checkSettings(o.Kind, o.Settings)
	for _, at := range places {
		if said := at.Modules[nameOfGCP]; said != nil {
			p, err := projectOf(&capacity.Settings{Placement: said})
			own := p.check()
			if err != nil {
				own = []error{err}
			}
			for _, fault := range own {
				faults = append(faults, fmt.Errorf("the member %s of the placement %s: %w", nameOfGCP, at.Name, fault))
			}
			if err != nil {
				continue
			}
			content, _ := json.Marshal(p.ofArgoCD) // strings: it cannot fail
			at.Modules = map[string]json.RawMessage{nameOfGCP: content}
		}
		faults = append(faults, argocd.CheckPlaces(nameOfGCP, []capacity.Placement{at})...)
	}
	return faults
}

// The admission policy takes words only (platform/a2p/applications.yaml), so a file has the pool of an audience as
// NUMBER.POOL.PROVIDER. The audience of GKE is a word.
var (
	inFull  = regexp.MustCompile(`^//iam\.googleapis\.com/projects/([^/]+)/locations/global/workloadIdentityPools/([^/]+)/providers/([^/]+)$`)
	inAWord = regexp.MustCompile(`^([0-9]+)\.([^./]+)\.([^./]+)$`)
)

func wordOf(audience string) string { return inFull.ReplaceAllString(audience, "$1.$2.$3") }

func audienceOf(word string) string {
	return inAWord.ReplaceAllString(word, "//iam.googleapis.com/projects/$1/locations/global/workloadIdentityPools/$2/providers/$3")
}

// storageOnGCP are the values of the chart platform/object-storage-gcp.
type storageOnGCP struct {
	storageValues
	SoftDeleteDays int    `json:"softDeleteDays"`
	Number         string `json:"number"`
	Audience       string `json:"audience"`
}

// accessOnGCP are those of platform/access-gcp.
type accessOnGCP struct {
	accessValues
	Number   string `json:"number"`
	Audience string `json:"audience"`
}

func (gcp) Render(o runplane.Order) ([]byte, error) {
	p, err := projectOf(o.Settings)
	if err != nil {
		return nil, err
	}
	settings := *o.Settings
	settings.Placement, _ = json.Marshal(p.ofArgoCD) // strings: it cannot fail
	o.Settings = &settings
	if o.Kind.Name == "access" {
		return argocd.RenderChart(o, "access-gcp", accessOnGCP{accessOf(o), p.Number, wordOf(p.Audience)})
	}
	v := storageOnGCP{storageValues: storageOf(o), Number: p.Number, Audience: wordOf(p.Audience)}
	v.SoftDeleteDays, _ = settings.Offering[recovery].(int)
	return argocd.RenderChart(o, "object-storage-gcp", v)
}

// Parse takes the project and the region from the file for who does not know the placement, as the program that compares all
// files of a merge request.
func (m gcp) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	var owner string
	var parameters capacity.Parameters
	var placement json.RawMessage
	var err error
	var p project
	at.Settings = &capacity.Settings{}
	if at.Kind.Name == "access" {
		var v accessOnGCP
		owner, placement, err = argocd.ReadChart(content, &v)
		at.UID, at.Settings.Service, parameters = v.UID, v.ServiceUID, v.parameters()
		at.Placement.Account = cmp.Or(at.Placement.Account, v.Account)
		p.Number, p.Audience = v.Number, audienceOf(v.Audience)
	} else {
		var v storageOnGCP
		owner, placement, err = argocd.ReadChart(content, &v)
		at.UID, parameters = v.UID, capacity.Parameters{"plan": v.Plan}
		at.Placement.Account, at.Placement.Region = cmp.Or(at.Placement.Account, v.Account), cmp.Or(at.Placement.Region, v.Region)
		at.Settings.Offering = capacity.Parameters{expiry: v.ExpireNoncurrentDays, recovery: v.SoftDeleteDays}
		p.Number, p.Audience = v.Number, audienceOf(v.Audience)
	}
	if err = errors.Join(append(p.check(), m.check(at), err)...); err != nil {
		return runplane.Order{}, err
	}
	if err = json.Unmarshal(placement, &p.ofArgoCD); err != nil {
		return runplane.Order{}, err
	}
	at.Settings.Placement, _ = json.Marshal(p) // strings: it cannot fail
	return runplane.ReadBack(m, at, content, owner, parameters)
}

func (gcp) Connection(o runplane.Order) *runplane.Connection {
	p, _ := projectOf(o.Settings)
	return runplane.ConnectionOnGCP(o, p.Audience)
}

func (m gcp) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	content, _ := m.Render(l.Order) // without one, nothing is as desired
	e, err := m.observe(ctx, l, content, wantedOnGCP(l.Order))
	if l.Kind.Name == "access" {
		e.Made = "" // another role makes another object, and nothing was lost with the former one
	}
	return e, err
}

type (
	labels struct {
		UID   string `json:"a2p-uid"`
		Owner string `json:"a2p-owner"`
	}
	bucketOnGCP struct {
		Project      string `json:"project"`
		Location     string `json:"location"`
		Uniform      bool   `json:"uniformBucketLevelAccess"`
		PublicAccess string `json:"publicAccessPrevention"`
		Versioning   struct {
			Enabled bool `json:"enabled"`
		} `json:"versioning"`
		SoftDelete struct {
			Seconds int `json:"retentionDurationSeconds"`
		} `json:"softDeletePolicy"`
		Rules  []endOnGCP `json:"lifecycleRule"`
		Labels labels     `json:"labels"`
	}
	endOnGCP struct {
		Action struct {
			Type string `json:"type"`
		} `json:"action"`
		Condition struct {
			Noncurrent int    `json:"daysSinceNoncurrentTime"`
			State      string `json:"withState"`
			Age        int    `json:"age"`
		} `json:"condition"`
	}
	grant struct {
		Bucket    string `json:"bucket"`
		Role      string `json:"role"`
		Member    string `json:"member"`
		Condition struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Expression  string `json:"expression"`
		} `json:"condition"`
	}
)

// wantedOnGCP are the managed resources of a Capacity. They say what the charts say: a test compares them.
func wantedOnGCP(o runplane.Order) []wanted {
	const api = "storage.gcp.m.upbound.io/"
	p, _ := projectOf(o.Settings)
	if o.Kind.Name == "access" {
		// The object has the role in its name, because a grant cannot get another one. That of the former role must be gone.
		role, former := "read-only", "read-write"
		if o.Parameters["role"] == former {
			role, former = former, role
		}
		one := wanted{kind: "BucketIAMMember", api: api + "v1beta1", name: o.ResourceName() + "-" + role, is: isGrant(o, p)}
		service, _ := o.Parameters["service"].(string)
		if kind, storage := capacity.ParseID(service); kind != nil && o.Settings != nil {
			one.on = &wanted{kind: "Bucket", api: api + "v1beta2", name: kind.ResourceName(storage), other: elsewhere(p, labels{o.Settings.Service, o.Owner})}
		}
		return []wanted{one, {kind: one.kind, api: one.api, name: o.ResourceName() + "-" + former}}
	}
	want := bucketOnGCP{Project: o.Placement.Account, Location: strings.ToUpper(o.Placement.Region), Uniform: true, PublicAccess: "enforced", Labels: labels{o.UID, o.Owner}}
	want.Versioning.Enabled = true
	end := endOnGCP{}
	end.Action.Type, end.Condition.State = "Delete", "ARCHIVED"
	if o.Settings != nil {
		end.Condition.Noncurrent, _ = o.Settings.Offering[expiry].(int)
		days, _ := o.Settings.Offering[recovery].(int)
		want.SoftDelete.Seconds = days * 24 * 60 * 60
	}
	want.Rules = []endOnGCP{end}
	return []wanted{{
		kind: "Bucket", api: api + "v1beta2", name: o.ResourceName(), external: runplane.NameInCloud(o, o.UID),
		is: func(have json.RawMessage) bool {
			var got bucketOnGCP
			if json.Unmarshal(have, &got) != nil {
				return false
			}
			// What ends an upload that was never finished ends nothing that somebody has.
			got.Rules = slices.DeleteFunc(got.Rules, func(r endOnGCP) bool { return r.Action.Type == "AbortIncompleteMultipartUpload" })
			return reflect.DeepEqual(got, want)
		},
		other: elsewhere(p, want.Labels),
	}}
}

// elsewhere says where a bucket is that is not in the project of the placement, or whose it is. Names are those of the whole
// world, and the provider takes over a bucket of this name in any project that lets it.
func elsewhere(p project, whose labels) func(json.RawMessage) string {
	return func(read json.RawMessage) string {
		var got struct {
			Number json.Number `json:"projectNumber"`
			Labels labels      `json:"labels"`
		}
		_ = json.Unmarshal(read, &got)
		switch {
		case got.Number == "" && got.Labels == labels{}: // nothing was read yet
			return ""
		case got.Number.String() != p.Number:
			return "in the project " + strconv.Quote(got.Number.String()) + ", and it should be in " + p.Number
		case got.Labels != whose:
			return "with the labels of something else"
		}
		return ""
	}
}

// isGrant says whether a grant is that of terraform/modules/gcp/access: one role on one bucket for one ServiceAccount.
func isGrant(o runplane.Order, p project) func(json.RawMessage) bool {
	text := func(parameter string) string { value, _ := o.Parameters[parameter].(string); return value }
	want := grant{Role: "roles/storage.objectViewer"}
	if text("role") == "read-write" {
		want.Role = "roles/storage.objectUser"
	}
	if kind, storage := capacity.ParseID(text("service")); kind != nil && o.Settings != nil {
		want.Bucket = runplane.NameInCloud(runplane.Order{Kind: kind, Name: storage}, o.Settings.Service)
	}
	want.Condition.Title, want.Condition.Description = o.UID, o.Owner
	want.Condition.Expression = `resource.name.startsWith("projects/_/buckets/` + want.Bucket + `")`
	namespace, account := capacity.Lookup("namespace").ResourceName(text("namespace")), text("service_account")
	number, pool, subject := p.Number, p.Audience, "ns/"+namespace+"/sa/"+account
	if parts := inFull.FindStringSubmatch(p.Audience); parts != nil {
		number, pool, subject = parts[1], parts[2], "system:serviceaccount:"+namespace+":"+account
	}
	want.Member = "principal://iam.googleapis.com/projects/" + number + "/locations/global/workloadIdentityPools/" + pool + "/subject/" + subject
	return func(have json.RawMessage) bool {
		var got grant
		if json.Unmarshal(have, &got) != nil {
			return false
		}
		got.Bucket = strings.TrimPrefix(got.Bucket, "b/") // the provider writes it so when it has read it
		return got == want
	}
}
