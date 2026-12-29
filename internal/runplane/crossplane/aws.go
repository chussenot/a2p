package crossplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
)

const nameOfAWS = "crossplane-aws"

// aws makes what is in an account of AWS.
type aws struct{ cloud }

// NewAWS is the module for what is made in an account of AWS.
func NewAWS(c runplane.Commits, o runplane.Objects) runplane.Module {
	return aws{cloud{c, o, nameOfAWS, "aws", "AWS", map[string][2]int{expiry: {1, 365}}, func(l runplane.Look) []string {
		if l.Kind.Name == "access" { // the name of its role says both
			return nil
		}
		return []string{l.Placement.Name, l.Placement.Account}
	}}}
}

func (m aws) CheckOffering(o capacity.Offering, places []capacity.Placement) []error {
	return append(m.checkSettings(o.Kind, o.Settings), argocd.CheckPlaces(nameOfAWS, places)...)
}

func (aws) Render(o runplane.Order) ([]byte, error) {
	if o.Kind.Name == "access" {
		return argocd.RenderChart(o, "access-aws", accessOf(o))
	}
	return argocd.RenderChart(o, "object-storage-aws", storageOf(o))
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
		at.UID, at.Settings.Service, parameters = v.UID, v.ServiceUID, v.parameters()
		at.Placement.Account = cmp.Or(at.Placement.Account, v.Account)
	} else {
		var v storageValues
		owner, at.Settings.Placement, err = argocd.ReadChart(content, &v)
		at.UID, at.Settings.Offering, parameters = v.UID, capacity.Parameters{expiry: v.ExpireNoncurrentDays}, capacity.Parameters{"plan": v.Plan}
		at.Placement.Account, at.Placement.Region = cmp.Or(at.Placement.Account, v.Account), cmp.Or(at.Placement.Region, v.Region)
	}
	if err = errors.Join(m.check(at), err); err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, owner, parameters)
}

func (aws) Connection(o runplane.Order) *runplane.Connection { return runplane.ConnectionOnAWS(o) }

func (m aws) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	content, _ := m.Render(l.Order) // without one, nothing is as desired
	return m.observe(ctx, l, content, wantedOnAWS(l.Order))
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

// wantedOnAWS are the managed resources of a Capacity. The others need the first. They say what the charts say: a test
// compares them.
func wantedOnAWS(o runplane.Order) []wanted {
	name := runplane.NameInCloud(o, o.UID)
	if o.Kind.Name == "access" {
		return accessOnAWS(o, name)
	}
	settings := func(kind string, is func(json.RawMessage) bool) wanted {
		return wanted{kind: kind, api: "s3.aws.m.upbound.io/v1beta1", name: o.ResourceName(), external: name, is: is}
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

func accessOnAWS(o runplane.Order, name string) []wanted {
	text := func(parameter string) string { value, _ := o.Parameters[parameter].(string); return value }
	bucket := ""
	if kind, storage := capacity.ParseID(text("service")); kind != nil && o.Settings != nil {
		bucket = "arn:aws:s3:::" + runplane.NameInCloud(runplane.Order{Kind: kind, Name: storage}, o.Settings.Service)
	}
	account := "arn:aws:iam::" + o.Placement.Account
	subject := "system:serviceaccount:" + capacity.Lookup("namespace").ResourceName(text("namespace")) + ":" + text("service_account")
	arn := account + ":role/a2p/" + o.Placement.Name + "/" + name
	return []wanted{
		{kind: "Role", api: "iam.aws.m.upbound.io/v1beta1", name: o.ResourceName(), external: name, is: func(have json.RawMessage) bool {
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
		}, other: func(read json.RawMessage) string {
			var got struct {
				ARN string `json:"arn"`
			}
			if _ = json.Unmarshal(read, &got); got.ARN == "" || got.ARN == arn {
				return ""
			}
			return "as " + got.ARN + ", and it should be " + arn
		}},
		{kind: "RolePolicy", api: "iam.aws.m.upbound.io/v1beta1", name: o.ResourceName(), is: has(rolePolicy{name, rights(bucket, o.Placement.Account, text("role"))})},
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
