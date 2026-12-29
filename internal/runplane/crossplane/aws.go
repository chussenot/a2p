package crossplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
)

const (
	nameOfAWS = "crossplane-aws"
	expiry    = "expire_noncurrent_days"
	storages  = "object-storage" // the kind that an access of this module is for
)

// aws makes what is in an account of AWS: a Capacity is an Application of Argo CD, whose chart has the managed
// resources of Crossplane (ADR-0021). What AWS has is what their provider last read there: a2p has no identity in it.
type aws struct {
	commits runplane.Commits
	objects runplane.Objects
}

// NewAWS is the module for what is made in an account of AWS.
func NewAWS(c runplane.Commits, o runplane.Objects) runplane.Module { return aws{c, o} }

func (aws) Describe() runplane.Description {
	return runplane.Description{
		Name: nameOfAWS, Contract: 3, Format: 2, Engine: "crossplane", Applied: "argocd", Available: "crossplane",
		Providers: map[string][]string{storages: {"aws"}, "access": {"aws"}},
	}
}

func (aws) CheckOffering(o capacity.Offering, places []capacity.Placement) []error {
	return append(checkSettings(o.Kind, o.Settings), argocd.CheckPlaces(nameOfAWS, places)...)
}

func checkSettings(kind string, s capacity.Parameters) (faults []error) {
	for _, setting := range slices.Sorted(maps.Keys(s)) {
		if setting != expiry || kind != storages {
			faults = append(faults, fmt.Errorf("the module %s has no setting %s for the kind %s", nameOfAWS, setting, kind))
		}
	}
	if days, _ := s[expiry].(int); kind == storages && (days < 1 || days > 365) {
		faults = append(faults, fmt.Errorf("the setting %s must be a number of days from 1 to 365", expiry))
	}
	return faults
}

func (aws) File(o runplane.Order) string {
	return path.Join(runplane.Root, nameOfAWS, o.Placement.Name, o.Kind.Name, o.Name+".json")
}

// storageValues are those that a2p gives the chart platform/object-storage-aws.
type storageValues struct {
	UID                  string `json:"uid"`
	Name                 string `json:"name"`
	Owner                string `json:"owner"`
	Plan                 string `json:"plan"`
	Placement            string `json:"placement"`
	Account              string `json:"account"`
	Region               string `json:"region"`
	ExpireNoncurrentDays int    `json:"expireNoncurrentDays"`
}

// accessValues are those that a2p gives the chart platform/access-aws.
type accessValues struct {
	UID            string `json:"uid"`
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Placement      string `json:"placement"`
	Account        string `json:"account"`
	Service        string `json:"service"`    // the name of a storage
	ServiceUID     string `json:"serviceUid"` // and its id: another one can have the name later
	Namespace      string `json:"namespace"`
	ServiceAccount string `json:"serviceAccount"`
	Role           string `json:"role"`
}

func (aws) Render(o runplane.Order) ([]byte, error) {
	if o.Kind.Name != "access" {
		v := storageValues{UID: o.UID, Name: o.Name, Owner: o.Owner, Placement: o.Placement.Name, Account: o.Placement.Account, Region: o.Placement.Region}
		v.Plan, _ = o.Parameters["plan"].(string)
		if o.Settings != nil {
			v.ExpireNoncurrentDays, _ = o.Settings.Offering[expiry].(int)
		}
		return argocd.RenderChart(o, "object-storage-aws", v)
	}
	v := accessValues{UID: o.UID, Name: o.Name, Owner: o.Owner, Placement: o.Placement.Name, Account: o.Placement.Account}
	service, _ := o.Parameters["service"].(string)
	_, v.Service = capacity.ParseID(service)
	v.Namespace, _ = o.Parameters["namespace"].(string)
	v.ServiceAccount, _ = o.Parameters["service_account"].(string)
	v.Role, _ = o.Parameters["role"].(string)
	if o.Settings != nil {
		v.ServiceUID = o.Settings.Service
	}
	return argocd.RenderChart(o, "access-aws", v)
}

// Parse takes the account and the region from the file for who does not know the placement, as the program that compares all
// files of a merge request.
func (m aws) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	var owner string
	var parameters capacity.Parameters
	var err error
	at.Settings = &capacity.Settings{}
	if at.Kind.Name == "access" {
		var v accessValues
		owner, at.Settings.Placement, err = argocd.ReadChart(content, &v)
		at.UID, at.Settings.Service, at.Placement.Account = v.UID, v.ServiceUID, cmp.Or(at.Placement.Account, v.Account)
		parameters = capacity.Parameters{"service": capacity.ID(storages, v.Service), "namespace": v.Namespace, "service_account": v.ServiceAccount, "role": v.Role}
		if runplane.NameOnAWS(at, v.ServiceUID) == "" {
			err = errors.Join(err, errors.New("the file has no id of the storage"))
		}
	} else {
		var v storageValues
		owner, at.Settings.Placement, err = argocd.ReadChart(content, &v)
		at.UID, at.Settings.Offering = v.UID, capacity.Parameters{expiry: v.ExpireNoncurrentDays}
		at.Placement.Account, at.Placement.Region = cmp.Or(at.Placement.Account, v.Account), cmp.Or(at.Placement.Region, v.Region)
		parameters = capacity.Parameters{"plan": v.Plan}
	}
	if runplane.NameOnAWS(at, at.UID) == "" {
		err = errors.Join(err, errors.New("the file has no id of a Capacity"))
	}
	if err = errors.Join(append(checkSettings(at.Kind.Name, at.Settings.Offering), err)...); err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, owner, parameters)
}

func (aws) Connection(o runplane.Order) *runplane.Connection { return runplane.ConnectionOnAWS(o) }

func (m aws) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	if l.Accepted == "" || l.UID == "" { // nothing was made, or nobody knows whose file was here, which has names of its own
		return runplane.Evidence{Resources: []capacity.Resource{}}, nil
	}
	s := runplane.NewSight(l, m.objects)
	content, _ := m.Render(l.Order) // without one, nothing is as desired
	e, err := argocd.ObserveChart(ctx, s, m.commits, content)
	if err != nil {
		return e, err
	}
	refusal := ""
	for i, w := range wantedOf(l.Order) {
		var live managed
		r := s.Resource(ctx, w.kind, l.ResourceName(), w.path(l.Order), &live, func() bool { return live.says(w) })
		switch {
		case r.State == capacity.Matching:
			r.Health, r.Message = live.health(w)
			if first := e.Resources[len(e.Resources)-i:]; i > 0 && r.Health == capacity.Broken && (first[0].State != capacity.Matching || first[0].Health != capacity.Working) {
				r.Health, r.Message = capacity.Pending, "It waits for the "+first[0].Kind+"." // its own error says only that this is not there
			} else if i == 0 && r.Health == capacity.Working {
				// Not before: a creation that AWS refuses has a time too. None when it took over what was there.
				e.Made = live.Metadata.Annotations["crossplane.io/external-create-succeeded"]
			}
		case r.State == capacity.Different && live.Metadata.DeletionTimestamp != "":
			if message, refused := live.refused(); refused && refusal == "" {
				refusal = message
			}
		}
		r.Message = withoutPlace(s, r.Message)
		e.Resources = append(e.Resources, r)
	}
	switch {
	case l.OnMain && l.Kind.Name == "access":
		e.Resources = append(e.Resources, s.Granted(ctx))
	case !l.OnMain && e.Execution == capacity.Executed:
		if slices.ContainsFunc(e.Resources, func(r capacity.Resource) bool { return r.State != capacity.Absent }) {
			if refusal != "" { // Argo CD did its part, and the cloud does not do its own
				e.Execution, e.Message = capacity.NotExecuted, withoutPlace(s, refusal)
			}
		} else {
			m.proven(ctx, s, &e)
		}
	}
	return e, nil
}

// proven is about a Capacity of which nothing is there. A cluster that was built again has nothing either, so that
// proves no end: the ConfigMap does which the jobs of the chart write (platform/object-storage-aws/files/record.sh).
func (m aws) proven(ctx context.Context, s *runplane.Sight, e *runplane.Evidence) {
	var record struct {
		Data map[string]string `json:"data"`
	}
	name := "a2p-" + s.UID
	r := s.Resource(ctx, "ConfigMap", name, "/api/v1/namespaces/a2p-jobs-"+s.Placement.Name+"/configmaps/"+name, &record, func() bool { return false })
	theirs := record.Data["kind"] == s.Kind.Name && record.Data["name"] == s.Name
	switch {
	case r.State == capacity.Unread:
		e.Resources = append(e.Resources, r)
		return
	case theirs && record.Data["state"] == "ended":
		return
	case theirs && record.Data["refused"] != "":
		e.Message = withoutPlace(s, record.Data["refused"])
	case theirs:
		e.Message = "The cluster has no proof that AWS removed it. The platform has to look."
	default:
		e.Message = "This cluster never had it whole, so nothing says that AWS removed it. The platform has to put its file back, or look."
	}
	e.Execution = capacity.NotExecuted
	e.Resources[1].State = capacity.Different // the bucket or the role: nobody has said that it is gone
}

// withoutPlace keeps from an agent where its Capacity is: that is for the log. An access says both in the name of its role.
func withoutPlace(s *runplane.Sight, message string) string {
	if s.Kind.Name == "access" || !strings.Contains(message, s.Placement.Name) && (s.Placement.Account == "" || !strings.Contains(message, s.Placement.Account)) {
		return message
	}
	s.Log.Warn("crossplane", "capacity", capacity.ID(s.Kind.Name, s.Name), "message", message)
	return "Crossplane: the owner has its message."
}

// wanted is one managed resource of a chart. It looks for what carries a promise: the rest is Argo CD's to compare.
type wanted struct {
	kind, group string
	external    string // the name in AWS, empty when another field says it
	arn         string // empty when it says no account
	is          func(have json.RawMessage) bool
}

func (w wanted) path(o runplane.Order) string {
	plural := strings.ToLower(w.kind) + "s"
	switch w.kind {
	case "BucketOwnershipControls":
		plural = "bucketownershipcontrols"
	case "RolePolicy":
		plural = "rolepolicies"
	}
	return "/apis/" + w.group + ".aws.m.upbound.io/v1beta1/namespaces/a2p-place-" + o.Placement.Name + "/" + plural + "/" + o.ResourceName()
}

// has says whether what a managed resource asks for, or has in AWS, holds all that is wanted. What it has besides is a
// default of Crossplane or of AWS.
func has[T any](want T) func(json.RawMessage) bool {
	return func(have json.RawMessage) bool {
		var got T
		return json.Unmarshal(have, &got) == nil && reflect.DeepEqual(got, want)
	}
}

type (
	tags struct {
		UID   string `json:"a2p:uid"`
		Owner string `json:"a2p:owner"`
	}
	bucket struct {
		Region string `json:"region"`
		Tags   tags   `json:"tags"`
	}
	ownership struct {
		Bucket string `json:"bucket"`
		Rule   struct {
			ObjectOwnership string `json:"objectOwnership"`
		} `json:"rule"`
	}
	publicAccess struct {
		Bucket                string `json:"bucket"`
		BlockPublicAcls       bool   `json:"blockPublicAcls"`
		BlockPublicPolicy     bool   `json:"blockPublicPolicy"`
		IgnorePublicAcls      bool   `json:"ignorePublicAcls"`
		RestrictPublicBuckets bool   `json:"restrictPublicBuckets"`
	}
	encryption struct {
		Bucket string           `json:"bucket"`
		Rule   []encryptionRule `json:"rule"`
	}
	encryptionRule struct {
		ByDefault struct {
			Algorithm string `json:"sseAlgorithm"`
		} `json:"applyServerSideEncryptionByDefault"`
	}
	versioning struct {
		Bucket        string `json:"bucket"`
		Configuration struct {
			Status string `json:"status"`
		} `json:"versioningConfiguration"`
	}
	lifecycle struct {
		Bucket string          `json:"bucket"`
		Rule   []lifecycleRule `json:"rule"`
	}
	lifecycleRule struct {
		Status     string          `json:"status"`
		Noncurrent []noncurrentEnd `json:"noncurrentVersionExpiration"`
	}
	noncurrentEnd struct {
		Days int `json:"noncurrentDays"`
	}
	role struct {
		Path     string   `json:"path"`
		Boundary string   `json:"permissionsBoundary"`
		Tags     tags     `json:"tags"`
		Trust    document `json:"assumeRolePolicy"`
	}
	rolePolicy struct {
		Role   string   `json:"role"`
		Policy document `json:"policy"`
	}
)

// wantedOf are the managed resources of a Capacity. The others need the first. They say what the charts say: a test
// compares them.
func wantedOf(o runplane.Order) []wanted {
	name := runplane.NameOnAWS(o, o.UID)
	if o.Kind.Name == "access" {
		return wantedOfAnAccess(o, name)
	}
	settings := func(kind string, is func(json.RawMessage) bool) wanted {
		return wanted{kind: kind, group: "s3", external: name, is: is}
	}
	owned, encrypted, versioned, kept := ownership{Bucket: name}, encryptionRule{}, versioning{Bucket: name}, noncurrentEnd{}
	owned.Rule.ObjectOwnership, encrypted.ByDefault.Algorithm, versioned.Configuration.Status = "BucketOwnerEnforced", "AES256", "Enabled"
	if o.Settings != nil {
		kept.Days, _ = o.Settings.Offering[expiry].(int)
	}
	return []wanted{
		settings("Bucket", has(bucket{o.Placement.Region, tags{o.UID, o.Owner}})),
		settings("BucketOwnershipControls", has(owned)),
		settings("BucketPublicAccessBlock", has(publicAccess{name, true, true, true, true})),
		settings("BucketServerSideEncryptionConfiguration", has(encryption{name, []encryptionRule{encrypted}})),
		settings("BucketVersioning", has(versioned)),
		settings("BucketLifecycleConfiguration", has(lifecycle{name, []lifecycleRule{{"Enabled", []noncurrentEnd{kept}}}})),
	}
}

func wantedOfAnAccess(o runplane.Order, name string) []wanted {
	text := func(parameter string) string { value, _ := o.Parameters[parameter].(string); return value }
	bucket := ""
	if kind, storage := capacity.ParseID(text("service")); kind != nil && o.Settings != nil {
		bucket = "arn:aws:s3:::" + runplane.NameOnAWS(runplane.Order{Kind: kind, Name: storage}, o.Settings.Service)
	}
	account := "arn:aws:iam::" + o.Placement.Account
	subject := "system:serviceaccount:" + capacity.Lookup("namespace").ResourceName(text("namespace")) + ":" + text("service_account")
	return []wanted{
		{kind: "Role", group: "iam", external: name, arn: account + ":role/a2p/" + o.Placement.Name + "/" + name, is: func(have json.RawMessage) bool {
			var got role
			if json.Unmarshal(have, &got) != nil {
				return false
			}
			// Which issuer signs the tokens is in the chart, where a2p does not see it. Whichever it is, the policy
			// names the same one everywhere.
			_, after, _ := strings.Cut(string(got.Trust), `"`+account+":oidc-provider/")
			issuer, _, _ := strings.Cut(after, `"`)
			return issuer != "" && got == role{
				"/a2p/" + o.Placement.Name + "/", account + ":policy/a2p-boundary", tags{o.UID, o.Owner}, trust(account, issuer, subject),
			}
		}},
		{kind: "RolePolicy", group: "iam", is: has(rolePolicy{name, rights(bucket, o.Placement.Account, text("role"))})},
	}
}

// trust lets one ServiceAccount take the role, as terraform/modules/aws/access does.
func trust(account, issuer, subject string) document {
	return documentOf(map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{
		"Effect": "Allow", "Action": "sts:AssumeRoleWithWebIdentity",
		"Principal": map[string]any{"Federated": account + ":oidc-provider/" + issuer},
		"Condition": map[string]any{"StringEquals": map[string]any{issuer + ":aud": "sts.amazonaws.com", issuer + ":sub": subject}},
	}}})
}

// rights is what the role may do, as terraform/modules/aws/access says it.
func rights(bucket, account, role string) document {
	only := map[string]any{"Bool": map[string]any{"aws:SecureTransport": "true"}, "StringEquals": map[string]any{"aws:ResourceAccount": account}}
	actions := []string{"s3:GetObject", "s3:GetObjectVersion"}
	if role == "read-write" {
		actions = append(actions, "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts")
	}
	return documentOf(map[string]any{"Version": "2012-10-17", "Statement": []any{
		map[string]any{"Effect": "Allow", "Action": []string{"s3:ListBucket", "s3:GetBucketLocation"}, "Resource": bucket, "Condition": only},
		map[string]any{"Effect": "Allow", "Action": actions, "Resource": bucket + "/*", "Condition": only},
	}})
}

// document is a policy, which is a text in a field. The same one can be written with other spaces and in another order:
// here it is always written in one way.
type document string

func documentOf(policy any) document {
	content, _ := json.Marshal(policy)
	return document(content)
}

// UnmarshalJSON reads the text of the field.
func (d *document) UnmarshalJSON(content []byte) error {
	var text string
	var policy any
	if err := json.Unmarshal(content, &text); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(text), &policy); err != nil {
		return err
	}
	*d = documentOf(policy)
	return nil
}

// managed is what the module looks at in a managed resource.
type managed struct {
	Metadata struct {
		Annotations       map[string]string `json:"annotations"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
		Generation        int64             `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		ForProvider json.RawMessage `json:"forProvider"`
	} `json:"spec"`
	Status struct {
		AtProvider json.RawMessage    `json:"atProvider"` // what the provider last read in AWS
		Conditions []managedCondition `json:"conditions"`
	} `json:"status"`
}

type managedCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Message            string `json:"message"`
	ObservedGeneration int64  `json:"observedGeneration"` // 0 after an operation in the background, and then for ever
}

// says is whether the object asks for what is wanted.
func (m managed) says(w wanted) bool {
	return m.Metadata.DeletionTimestamp == "" && w.is(m.Spec.ForProvider) &&
		(w.external == "" || m.Metadata.Annotations["crossplane.io/external-name"] == w.external)
}

// condition is the status of one that is about the object as it is now, empty when there is none.
func (m managed) condition(name string) (status, message string) {
	for _, c := range m.Status.Conditions {
		if c.Type == name && (c.ObservedGeneration == 0 || c.ObservedGeneration == m.Metadata.Generation) {
			return c.Status, c.Message
		}
	}
	return "", ""
}

// refused is the error of the last reconciliation, if it had one.
func (m managed) refused() (string, bool) {
	status, message := m.condition("Synced")
	return "Crossplane: " + message, status == "False"
}

// health applies the table of the design of run-crossplane-on-aws to an object that asks for what is wanted.
func (m managed) health(w wanted) (capacity.Health, string) {
	if m.Metadata.Annotations["crossplane.io/paused"] == "true" {
		return capacity.Broken, "Crossplane does not look after it: it was paused by the platform."
	}
	if message, refused := m.refused(); refused {
		return capacity.Broken, message
	}
	var read struct {
		ARN string `json:"arn"`
	}
	if _ = json.Unmarshal(m.Status.AtProvider, &read); w.arn != "" && read.ARN != "" && read.ARN != w.arn {
		return capacity.Broken, "AWS has this " + w.kind + " as " + read.ARN + ", and it should be " + w.arn + "."
	}
	synced, _ := m.condition("Synced")
	ready, _ := m.condition("Ready")
	switch {
	case synced != "True" || ready != "True":
		return capacity.Pending, "Crossplane has not reported the " + w.kind + " as ready yet."
	case !w.is(m.Status.AtProvider):
		return capacity.Pending, "Crossplane has not read the " + w.kind + " in AWS as it is on main yet."
	}
	return capacity.Working, ""
}
