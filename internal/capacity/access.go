package capacity

import (
	"fmt"
	"regexp"
)

// objectStorage is a place for objects in a cloud (capacity-object-storage). What a plan has is for the
// configuration to say: a2p has no account of its own.
var objectStorage = &Kind{
	Name:     "object-storage",
	Prefix:   "os",
	Since:    "2027-01-01",
	Declared: true,
	Description: "A bucket for objects, empty at first, encrypted at rest and closed to the public, which refuses connections without TLS. " +
		"It serves only the workloads that have an access to it: request one for each. " +
		"An object that is overwritten or deleted keeps its former version for the days that the plan says, and there is no other backup. " +
		"A release removes the bucket only when it is empty: delete the objects first, and it ends by itself when the last former version has expired.",
	ConnectsBy: "access",
	Interface:  "s3",
	Attributes: []string{"bucket", "region"},
	Clouds: map[string]Cloud{"gcp": {
		Interface:  "gcs",
		Attributes: []string{"bucket"},
		Remains:    "Google keeps the bucket and what was deleted in it for {soft_delete_days} days, and it is paid for until then.",
		Plans: "It is Cloud Storage, which a client for S3 cannot use. Google refuses a name with google in it. " +
			"Who can write can also delete former versions: Google keeps what was deleted for {soft_delete_days} days, in which it can be brought back.",
		Refuses: func(name string, _ Parameters) []Problem {
			if googlePattern.MatchString(name) {
				return []Problem{{"$.name", "name must not have google, or something like it, in it: Google refuses such a bucket"}}
			}
			return nil
		},
	}},
	Parameters: []Parameter{{
		Name: planName, Type: "string", Required: true, Minimum: 1, Maximum: 32, Immutable: true,
		Description: "What you get, which cannot be changed afterwards.",
	}},
	Loss: "the bucket, and only when it is empty: while it has an object, a former version or a delete marker, nothing is removed and the release fails. " +
		"It ends by itself once the owner has deleted the objects and the former versions have expired, or an administrator of the account has removed them",
}

// googlePattern has what Google says that it refuses. Of what else it finds similar, the engine reports the refusal.
var googlePattern = regexp.MustCompile(`g[o0]{2}gle`)

// longestSubject is what Google takes, less "system:serviceaccount:a2p-ns-" and the colon between both names.
const longestSubject = 127 - 30

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// access is the use of a service by the own identity of a workload, without a credential to keep
// (capacity-access). The server treats what it names like an attachment does.
var access = &Kind{
	Name:     "access",
	Prefix:   "acc",
	Since:    "2027-01-01",
	Declared: true,
	Description: "The use of one of your services by the pods that run as one ServiceAccount of one of your namespaces. " +
		"There is no key and no Secret: a pod exchanges the token of its ServiceAccount for a session of the cloud, with what the connection says. " +
		"While it lives, its service and its namespace cannot be released. " +
		"After a release or a lower role, a session that exists can still be used for some time.",
	Interface:  "aws-role",
	Attributes: []string{"role_arn", "audience"},
	Clouds: map[string]Cloud{"gcp": {
		Interface:  "gcp-principal",
		Attributes: []string{"audience"},
		Refuses: func(_ string, p Parameters) []Problem {
			namespace, _ := p["namespace"].(string)
			account, _ := p["service_account"].(string)
			if len(namespace)+len(account) > longestSubject {
				return []Problem{{"$.parameters.service_account", fmt.Sprintf(
					"namespace and service_account must have at most %d characters together: Google gives no token to a longer identity", longestSubject)}}
			}
			return nil
		},
	}},
	Once:  []string{"service", "namespace", "service_account"},
	Taken: "must not have this service by another access of yours, whose role you can change",
	Parameters: []Parameter{
		serviceOf("access", "The id of the Capacity to use, as object-storage.orders: one of yours, of a kind that connects by access. It cannot be changed afterwards.",
			"be the id of a Capacity of a kind that connects by access, as object-storage.orders"),
		namespaceParameter("The name of your namespace Capacity in which the pods are, as team-a. It cannot be changed afterwards."),
		{
			Name: "service_account", Type: "string", Required: true, Minimum: 1, Maximum: 63, Immutable: true,
			Description: "The name of the ServiceAccount that the pods run as. It need not exist yet. It cannot be changed afterwards.",
			valid: func(name, _ string) string {
				if !labelPattern.MatchString(name) {
					return "have 1 to 63 lower-case letters, digits and hyphens, and start and end with a letter or a digit"
				}
				return ""
			},
		},
		{
			Name: "role", Type: "string", Required: true, Minimum: 9, Maximum: 10, Values: []string{"read-only", "read-write"},
			Description: "read-only reads and lists objects; read-write also writes and deletes them.",
		},
	},
	Loss: "the access: sessions that exist end after some time, no new one can be had, and the pods that use it will fail. The data of the service stays",
}
