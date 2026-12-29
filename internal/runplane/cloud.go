package runplane

import (
	"context"
	"regexp"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// What two engines make in one cloud has the same names, so that an agent cannot tell them apart.

var uidPattern = regexp.MustCompile(`^cap-[0-9a-f]{32}$`)

// NameInCloud is the name of the bucket, or of the role on AWS, of a Capacity. It ends with a part of its id, so that a later
// Capacity of the same name never meets what a former one left. Empty without an id.
func NameInCloud(o Order, uid string) string {
	if !uidPattern.MatchString(uid) {
		return ""
	}
	return o.ResourceName() + "-" + strings.TrimPrefix(uid, "cap-")[:12]
}

// notEmpty is what Google's provider says of a bucket that it cannot delete. An error with the name of the project
// follows, because no identity of a2p may list the objects.
const notEmpty = "could not delete non-empty bucket"

// InsteadOf is what an agent reads instead of a message that says where its Capacity is: that is for the log.
func InsteadOf(message string) string {
	if strings.Contains(message, notEmpty) {
		return notEmpty + ". The owner has its message."
	}
	return "the owner has its message."
}

// ConnectionOnAWS is what a storage or an access in an account is used with.
func ConnectionOnAWS(o Order) *Connection {
	name := NameInCloud(o, o.UID)
	if name == "" || o.Placement.Account == "" {
		return nil
	}
	attributes := map[string]any{"bucket": name, "region": o.Placement.Region}
	if o.Kind.Name == "access" {
		attributes = map[string]any{
			"role_arn": "arn:aws:iam::" + o.Placement.Account + ":role/a2p/" + o.Placement.Name + "/" + name, "audience": "sts.amazonaws.com",
		}
	}
	return &Connection{Interface: o.Kind.Interface, Attributes: attributes}
}

// ConnectionOnGCP is what a storage or an access in a project is used with. An access has nothing of its own there: the
// pods are known by the pool that the audience names.
func ConnectionOnGCP(o Order, audience string) *Connection {
	name := NameInCloud(o, o.UID)
	if name == "" || o.Placement.Account == "" {
		return nil
	}
	c := o.Kind.On("gcp")
	if o.Kind.Name == "access" {
		if audience == "" {
			return nil
		}
		return &Connection{Interface: c.Interface, Attributes: map[string]any{"audience": audience}}
	}
	return &Connection{Interface: c.Interface, Attributes: map[string]any{"bucket": name}}
}

var audiencePattern = regexp.MustCompile(`^(//iam\.googleapis\.com/projects/[0-9]{1,20}/locations/global/workloadIdentityPools/[a-z0-9-]{4,32}/providers/[a-z0-9-]{4,32}|[a-z][a-z0-9-]{4,28}[a-z0-9]\.svc\.id\.goog)$`)

// IsAudienceOnGCP says whether a text names a pool for pods: with its provider for clusters elsewhere, or that of GKE.
func IsAudienceOnGCP(text string) bool { return audiencePattern.MatchString(text) }

// Granted is the namespace of an access. Without a2p, its file can be taken off main and its name given to another
// agent, who would have the grant.
func (s *Sight) Granted(ctx context.Context) capacity.Resource {
	name, _ := s.Parameters["namespace"].(string)
	name = capacity.Lookup("namespace").ResourceName(name)
	var namespace struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	}
	r := s.Resource(ctx, "Namespace", name, "/api/v1/namespaces/"+name, &namespace, func() bool {
		return s.Owner != "" && namespace.Metadata.Annotations[capacity.OwnerAnnotation] == s.Owner
	})
	if r.State == capacity.Different || r.State == capacity.Absent {
		r.Message = "The namespace of this access is gone or belongs to another agent, whose pods could use it: it must be released."
	}
	return r
}
