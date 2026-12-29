package runplane

import (
	"context"
	"regexp"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// What two engines make in an account of AWS has the same names, so that an agent cannot tell them apart.

var uidPattern = regexp.MustCompile(`^cap-[0-9a-f]{32}$`)

// NameOnAWS is the name of the bucket or of the role of a Capacity. It ends with a part of its id, so that a later
// Capacity of the same name never meets what a former one left. Empty without an id.
func NameOnAWS(o Order, uid string) string {
	if !uidPattern.MatchString(uid) {
		return ""
	}
	return o.ResourceName() + "-" + strings.TrimPrefix(uid, "cap-")[:12]
}

// ConnectionOnAWS is what a storage or an access in an account is used with.
func ConnectionOnAWS(o Order) *Connection {
	name := NameOnAWS(o, o.UID)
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
