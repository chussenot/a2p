package capacity

import (
	"regexp"
	"slices"
)

var aliasPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`)

// attachmentValues are those a2p gives the chart of an attachment. The service is the name
// alone, with its kind and its namespace as a2p names it: the chart has no table of prefixes.
type attachmentValues struct {
	Name             string `json:"name"`
	Owner            string `json:"owner"`
	ServiceKind      string `json:"serviceKind"`
	Service          string `json:"service"`
	ServiceNamespace string `json:"serviceNamespace"`
	Namespace        string `json:"namespace"`
	Alias            string `json:"alias"`
	Rotation         int    `json:"rotation"`
}

// SecretReference names a Secret and the keys of its data: never a value.
type SecretReference struct {
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	Keys      []string `json:"keys"`
}

// Credential is the connection of an attachment: the Secret that holds its credential.
type Credential struct {
	Secret SecretReference `json:"secret"`
}

// attachmentSource is what the Application of an attachment must install.
func attachmentSource(name, owner string, p Parameters) ApplicationSource {
	v := attachmentValues{Name: name, Owner: owner}
	id, _ := p["service"].(string)
	if k, service := ParseID(id); k != nil {
		v.ServiceKind, v.Service, v.ServiceNamespace = k.Name, service, k.ResourceName(service)
	}
	v.Namespace, _ = p["namespace"].(string)
	v.Alias, _ = p["alias"].(string)
	v.Rotation, _ = p["rotation"].(int)
	return chartSource("attachment", v)
}

// Reference is a Capacity that an attachment names in one of its parameters.
type Reference struct {
	Parameter string
	Kind      *Kind
	Name      string
}

// References are the Capacities that a Capacity of this kind names with these parameters, in
// the order in which they are checked: for an attachment its service, then its namespace.
// Both must be the requesting agent's, on main and in the registry.
func (k *Kind) References(p Parameters) []Reference {
	if k != Attachment {
		return nil
	}
	id, _ := p["service"].(string)
	service, name := ParseID(id)
	ns, _ := p["namespace"].(string)
	return []Reference{{"service", service, name}, {"namespace", namespace, ns}}
}

// NamedBy returns what the parameters of an attachment have when it names this Capacity: as
// its namespace, or as its service.
func NamedBy(kind, name string) Parameters {
	if kind == namespace.Name {
		return Parameters{"namespace": name}
	}
	return Parameters{"service": ID(kind, name)}
}

// SameSecret returns what the parameters of another attachment have when its Secret is the
// one of these: one alias in one namespace is one Secret.
func SameSecret(p Parameters) Parameters {
	return Parameters{"namespace": p["namespace"], "alias": p["alias"]}
}

// Attachment is the kind attachment: a user and a password of a service, for the pods of a
// namespace (ADR-0014). The server checks what it names when it accepts its creation
// (References), and refuses a release of what a living one names.
var Attachment = &Kind{
	Name:        "attachment",
	Prefix:      "att",
	Since:       "2026-12-25",
	Provisioner: "argocd",
	Executes:    "argocd",
	Provides:    "argocd",
	Description: "A user and a password of one of your services, for the pods of one of your namespaces: " +
		"the Secret a2p-att-ALIAS of the namespace a2p-ns-NAMESPACE, with the keys host, port, username, password, url and rotation, and database for a postgresql or a mysql, or vhost for a rabbitmq. For a kafka, it has bootstrap, mechanism and protocol instead of url. " +
		"The user is att_NAME. The password is made in the cluster, and a2p never reads it: ready says that the credential of this rotation was delivered. " +
		"A greater rotation makes another password: the former one is refused at once, logins fail for some seconds, and a pod that read the Secret at its start must start again. " +
		"A degraded attachment whose service and namespace are there is repaired by a greater rotation. " +
		"While it lives, its service and its namespace cannot be released.",
	Parameters: []Parameter{
		{
			Name: "service", Type: "string", Required: true, Minimum: 3, Maximum: 64, Immutable: true,
			Description: "The id of the Capacity to attach, as redis.orders: one of yours, of a kind that can be attached. It cannot be changed afterwards.",
			valid: func(id string) string {
				if k, _ := ParseID(id); k == nil || !k.Attachable {
					return "be the id of a Capacity of a kind that can be attached, as redis.orders"
				}
				return ""
			},
		},
		{
			Name: "namespace", Type: "string", Required: true, Minimum: 1, Maximum: 40, Immutable: true,
			Description: "The name of your namespace Capacity whose pods get the credential, as team-a. It cannot be changed afterwards.",
			valid: func(name string) string {
				if !ValidName(name) {
					return "be the name of a namespace Capacity, as team-a"
				}
				return ""
			},
		},
		{
			Name: "alias", Type: "string", Required: true, Minimum: 1, Maximum: 20, Immutable: true,
			Description: "The Secret is a2p-att-ALIAS: 1 to 20 lower-case letters, digits and hyphens, " +
				"which start with a letter and do not end with a hyphen. One alias in a namespace. It cannot be changed afterwards.",
			valid: func(alias string) string {
				if !aliasPattern.MatchString(alias) {
					return "have 1 to 20 lower-case letters, digits and hyphens, start with a letter and not end with a hyphen"
				}
				return ""
			},
		},
		{
			Name: "rotation", Type: "integer", Required: true, Minimum: 1, Maximum: 1000000, rising: true,
			Description: "A whole number that only goes up. Each greater one makes a new password, and the former one stops working.",
		},
	},
	Loss:      "the user and the password of the attachment: the credential stops working, and the pods that use it will fail. The data of the service stays",
	directory: "platform/a2p-attachments",
	render: func(name, owner string, p Parameters) any {
		a := application("a2p-att-"+name, owner, attachmentSource(name, owner, p))
		// Argo CD adds the two of the job that drops the user, and a2p-attachments removes
		// what the file does not have: without them here, the user would stay.
		a.Metadata.Finalizers = append(a.Metadata.Finalizers, "post-delete-finalizer.argocd.argoproj.io", "post-delete-finalizer.argocd.argoproj.io/cleanup")
		// A deletion waits for the retries of a failing synchronization: five, with the waits of a2p-caches.
		retry := &SyncRetry{Limit: 5}
		retry.Backoff.Duration, retry.Backoff.Factor, retry.Backoff.MaxDuration = "10s", 2, "1m"
		a.Spec.SyncPolicy.Retry = retry
		return a
	},
	parse: func(content []byte) (string, Parameters, error) {
		var v attachmentValues
		owner, err := parseApplication(content, &v)
		return owner, Parameters{"service": ID(v.ServiceKind, v.Service), "namespace": v.Namespace, "alias": v.Alias, "rotation": v.Rotation}, err
	},
	connection: func(_ string, p Parameters) any {
		ns, _ := p["namespace"].(string)
		alias, _ := p["alias"].(string)
		id, _ := p["service"].(string)
		service, _ := ParseID(id)
		if ns == "" || alias == "" || service == nil || service.secretKeys == nil {
			return nil
		}
		// The keys are those the chart of an attachment writes for the kind of the service.
		return Credential{SecretReference{Namespace: namespace.ResourceName(ns), Name: "a2p-att-" + alias, Keys: slices.Clone(service.secretKeys)}}
	},
}
