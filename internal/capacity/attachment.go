package capacity

import "regexp"

var aliasPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`)

// Reference is a Capacity that an attachment, or an access, names in one of its parameters.
type Reference struct {
	Parameter string
	Kind      *Kind
	Name      string
}

// References are the Capacities that a Capacity of this kind names with these parameters, in
// the order in which they are checked: for one that connects its service, then its namespace.
// Both must be the requesting agent's, on main and in the registry.
func (k *Kind) References(p Parameters) []Reference {
	if !k.Connects() {
		return nil
	}
	id, _ := p["service"].(string)
	service, name := ParseID(id)
	ns, _ := p["namespace"].(string)
	return []Reference{{"service", service, name}, {"namespace", namespace, ns}}
}

// Connects says that a Capacity of this kind gives the workloads of a namespace the use of a service.
func (k *Kind) Connects() bool { return len(k.Once) > 0 }

// Connecting are the names of the kinds that connect.
func Connecting() (names []string) {
	for _, k := range kinds {
		if k.Connects() {
			names = append(names, k.Name)
		}
	}
	return names
}

// NamedBy returns what the parameters of one that connects have when it names this Capacity: as
// its namespace, or as its service.
func NamedBy(kind, name string) Parameters {
	if kind == namespace.Name {
		return Parameters{"namespace": name}
	}
	return Parameters{"service": ID(kind, name)}
}

// serviceOf is the parameter service of the kind with this name.
func serviceOf(connector, description, wrong string) Parameter {
	return Parameter{
		Name: "service", Type: "string", Required: true, Minimum: 3, Maximum: 64, Immutable: true, Description: description,
		valid: func(id, version string) string {
			if k, _ := ParseID(id); k == nil || k.ConnectsBy != connector || version != "" && !k.In(version) {
				return wrong
			}
			return ""
		},
	}
}

func namespaceParameter(description string) Parameter {
	return Parameter{
		Name: "namespace", Type: "string", Required: true, Minimum: 1, Maximum: 40, Immutable: true, Description: description,
		valid: func(name, _ string) string {
			if !ValidName(name) {
				return "be the name of a namespace Capacity, as team-a"
			}
			return ""
		},
	}
}

// Attachment is the kind attachment: a user and a password of a service, for the pods of a
// namespace (ADR-0014). The server checks what it names when it accepts its creation
// (References), and refuses a release of what a living one names.
var Attachment = &Kind{
	Name:   "attachment",
	Prefix: "att",
	Since:  "2026-12-25",
	Description: "A user and a password of one of your services, for the pods of one of your namespaces: " +
		"the Secret a2p-att-ALIAS of the namespace a2p-ns-NAMESPACE, with the keys host, port, username, password, url and rotation, and database for a postgresql or a mysql, or vhost for a rabbitmq. For a kafka, it has bootstrap, mechanism and protocol instead of url. " +
		"The user is att_NAME. The password is made in the cluster, and a2p never reads it: ready says that the credential of this rotation was delivered. " +
		"A greater rotation makes another password: the former one is refused at once, logins fail for some seconds, and a pod that read the Secret at its start must start again. " +
		"A degraded attachment whose service and namespace are there is repaired by a greater rotation. " +
		"While it lives, its service and its namespace cannot be released.",
	Once:  []string{"namespace", "alias"}, // which name one Secret
	Taken: "must not be that of another attachment of yours in the same namespace",
	Parameters: []Parameter{
		serviceOf("attachment", "The id of the Capacity to attach, as redis.orders: one of yours, of a kind that can be attached. It cannot be changed afterwards.",
			"be the id of a Capacity of a kind that can be attached, as redis.orders"),
		namespaceParameter("The name of your namespace Capacity whose pods get the credential, as team-a. It cannot be changed afterwards."),
		{
			Name: "alias", Type: "string", Required: true, Minimum: 1, Maximum: 20, Immutable: true,
			Description: "The Secret is a2p-att-ALIAS: 1 to 20 lower-case letters, digits and hyphens, " +
				"which start with a letter and do not end with a hyphen. One alias in a namespace. It cannot be changed afterwards.",
			valid: func(alias, _ string) string {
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
	Loss: "the user and the password of the attachment: the credential stops working, and the pods that use it will fail. The data of the service stays",
}
