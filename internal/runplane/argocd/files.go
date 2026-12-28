package argocd

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// format is how the files of a kind are made and read. Format 2 has the same Application, and says besides
// which Capacity it is of, and what was decided for it.
type format struct {
	directory string // of the files of format 1
	render    func(runplane.Order) application
	parse     func(at runplane.Order, content []byte) (runplane.Order, error)
	// connection is that of a kind which has one.
	connection func(runplane.Order) any
}

// formats has every kind of the module. The ports are those of the charts.
var formats = map[string]format{
	"cache":      cache,
	"redis":      service("redis", 6379),
	"postgresql": service("postgresql", 5432),
	"mysql":      service("mysql", 3306),
	"rabbitmq":   service("rabbitmq", 5672),
	"kafka":      service("kafka", 9092),
	"attachment": attachment,
}

// application is Argo CD's object for a Capacity that it installs from a chart of the repository.
type application struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name        string            `json:"name"`
		Namespace   string            `json:"namespace"`
		Annotations map[string]string `json:"annotations"`
		Finalizers  []string          `json:"finalizers,omitempty"`
	} `json:"metadata"`
	Spec struct {
		Project     string `json:"project"`
		Source      source `json:"source"`
		Destination struct {
			Server string `json:"server"`
		} `json:"destination"`
		SyncPolicy struct {
			Automated struct {
				Prune    bool `json:"prune"`
				SelfHeal bool `json:"selfHeal"`
			} `json:"automated"`
			// Retry is that of a kind whose file limits the attempts of a synchronization.
			Retry *syncRetry `json:"retry,omitempty"`
		} `json:"syncPolicy"`
	} `json:"spec"`
}

// syncRetry is how often Argo CD makes a failed synchronization again, and how long it waits.
type syncRetry struct {
	Limit   int `json:"limit"`
	Backoff struct {
		Duration    string `json:"duration"`
		Factor      int    `json:"factor"`
		MaxDuration string `json:"maxDuration"`
	} `json:"backoff"`
}

// source is what an Application installs: a chart of the repository, with the values a2p gives it,
// which are those of the kind.
type source struct {
	RepoURL        string `json:"repoURL"`
	TargetRevision string `json:"targetRevision"`
	Path           string `json:"path"`
	Helm           struct {
		ValuesObject json.RawMessage `json:"valuesObject"`
	} `json:"helm"`
}

// newApplication is the file of a Capacity that Argo CD installs from a chart: an Application with
// the name of the Capacity's resources, kept in step with main.
func newApplication(o runplane.Order, chart string, values any) application {
	a := application{APIVersion: "argoproj.io/v1alpha1", Kind: "Application"}
	a.Metadata.Name, a.Metadata.Namespace = o.ResourceName(), "argocd"
	a.Metadata.Annotations = map[string]string{capacity.OwnerAnnotation: o.Owner}
	// Argo CD removes what the Application installed before the Application itself.
	a.Metadata.Finalizers = []string{"resources-finalizer.argocd.argoproj.io"}
	a.Spec.Project = ofTheCode.Project
	a.Spec.Source = source{RepoURL: ofTheCode.Repository, TargetRevision: ofTheCode.Revision, Path: "platform/" + chart}
	a.Spec.Source.Helm.ValuesObject, _ = json.Marshal(values) // strings and whole numbers: it cannot fail
	a.Spec.Destination.Server = "https://kubernetes.default.svc"
	a.Spec.SyncPolicy.Automated.Prune, a.Spec.SyncPolicy.Automated.SelfHeal = true, true
	return a
}

// parseApplication reads such a file with its values. ReadBack then compares the whole file with the one
// a2p writes for what was found.
func parseApplication(content []byte, values any) (a application, err error) {
	if err = capacity.DecodeStrict(content, &a); err == nil {
		err = capacity.DecodeStrict(a.Spec.Source.Helm.ValuesObject, values)
	}
	return a, err
}

// chartValues are those a2p gives the chart of a cache or of a service. A kind with plans gives the
// name of the plan and its settings, those that its plans have, so that the chart needs no table; a
// cache has neither a plan nor storage.
type chartValues struct {
	UID            string `json:"uid,omitempty"` // from format 2 on
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Plan           string `json:"plan,omitempty"`
	MemoryMiB      int    `json:"memoryMiB"`
	StorageMiB     int    `json:"storageMiB,omitempty"`
	MaxConnections int    `json:"maxConnections,omitempty"`
}

var cache = format{
	directory: "platform/a2p-caches",
	render: func(o runplane.Order) application {
		memory, _ := o.Parameters["memory_mib"].(int)
		return newApplication(o, "cache", chartValues{Name: o.Name, Owner: o.Owner, MemoryMiB: memory})
	},
	parse: func(at runplane.Order, content []byte) (runplane.Order, error) {
		var v chartValues
		a, err := parseApplication(content, &v)
		at.Owner, at.Parameters = a.Metadata.Annotations[capacity.OwnerAnnotation], capacity.Parameters{"memory_mib": v.MemoryMiB}
		return at, err
	},
}

// address is the connection of a service: where it listens inside the cluster.
type address struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// service is the format of a kind of service (ADR-0014): an Application of the chart platform/<kind>,
// written in platform/a2p-<kind>, which listens at <kind>.a2p-<prefix>-<name>.svc on this port. Its
// file states the settings of the plan, and reading it compares them with the table of the kind.
func service(kind string, port int) format {
	return format{
		directory: "platform/a2p-" + kind,
		render: func(o runplane.Order) application {
			v := chartValues{Name: o.Name, Owner: o.Owner}
			v.Plan, _ = o.Parameters["plan"].(string)
			if o.Format > 1 {
				v.UID = o.UID
				if o.Settings != nil {
					v.MemoryMiB, _ = o.Settings.Offering["memory_mib"].(int)
					v.StorageMiB, _ = o.Settings.Offering["storage_mib"].(int)
					v.MaxConnections, _ = o.Settings.Offering["max_connections"].(int)
				}
			} else if i := slices.IndexFunc(o.Kind.Plans, func(plan capacity.Plan) bool { return plan.Name == v.Plan }); i >= 0 {
				plan := o.Kind.Plans[i]
				v.MemoryMiB, v.StorageMiB, v.MaxConnections = plan.MemoryMiB, plan.StorageMiB, plan.MaxConnections
			}
			return newApplication(o, kind, v)
		},
		parse: func(at runplane.Order, content []byte) (runplane.Order, error) {
			var v chartValues
			a, err := parseApplication(content, &v)
			at.Owner, at.Parameters = a.Metadata.Annotations[capacity.OwnerAnnotation], capacity.Parameters{"plan": v.Plan}
			switch k := capacity.Lookup(kind); {
			case err != nil:
			case at.Format > 1:
				at, err = decided(at, a, v.UID, "", v)
			case !slices.ContainsFunc(k.Plans, func(plan capacity.Plan) bool { return plan.Name == v.Plan }):
				err = fmt.Errorf("a2p has no settings for the plan %q", v.Plan)
			}
			return at, err
		},
		connection: func(o runplane.Order) any {
			return address{Host: kind + "." + o.ResourceName() + ".svc", Port: port}
		},
	}
}

// attachmentValues are those a2p gives the chart of an attachment. The service is the name
// alone, with its kind and its namespace as a2p names it: the chart has no table of prefixes.
type attachmentValues struct {
	UID              string `json:"uid,omitempty"`        // from format 2 on, like the next one
	ServiceUID       string `json:"serviceUid,omitempty"` // of the service that is meant: another one can have its name later
	Name             string `json:"name"`
	Owner            string `json:"owner"`
	ServiceKind      string `json:"serviceKind"`
	Service          string `json:"service"`
	ServiceNamespace string `json:"serviceNamespace"`
	Namespace        string `json:"namespace"`
	Alias            string `json:"alias"`
	Rotation         int    `json:"rotation"`
}

// secretReference names a Secret and the keys of its data: never a value.
type secretReference struct {
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	Keys      []string `json:"keys"`
}

// credential is the connection of an attachment: the Secret that holds its credential.
type credential struct {
	Secret secretReference `json:"secret"`
}

var attachment = format{
	directory: "platform/a2p-attachments",
	render: func(o runplane.Order) application {
		v := attachmentValues{Name: o.Name, Owner: o.Owner}
		id, _ := o.Parameters["service"].(string)
		if k, service := capacity.ParseID(id); k != nil {
			v.ServiceKind, v.Service, v.ServiceNamespace = k.Name, service, k.ResourceName(service)
		}
		v.Namespace, _ = o.Parameters["namespace"].(string)
		v.Alias, _ = o.Parameters["alias"].(string)
		v.Rotation, _ = o.Parameters["rotation"].(int)
		if o.Format > 1 && o.Settings != nil {
			v.UID, v.ServiceUID = o.UID, o.Settings.Service
		}
		a := newApplication(o, "attachment", v)
		// Argo CD adds the two of the job that drops the user, and a2p-attachments removes
		// what the file does not have: without them here, the user would stay.
		a.Metadata.Finalizers = append(a.Metadata.Finalizers, "post-delete-finalizer.argocd.argoproj.io", "post-delete-finalizer.argocd.argoproj.io/cleanup")
		// A deletion waits for the retries of a failing synchronization: five, with the waits of a2p-caches.
		retry := &syncRetry{Limit: 5}
		retry.Backoff.Duration, retry.Backoff.Factor, retry.Backoff.MaxDuration = "10s", 2, "1m"
		a.Spec.SyncPolicy.Retry = retry
		return a
	},
	parse: func(at runplane.Order, content []byte) (runplane.Order, error) {
		var v attachmentValues
		a, err := parseApplication(content, &v)
		at.Owner = a.Metadata.Annotations[capacity.OwnerAnnotation]
		at.Parameters = capacity.Parameters{"service": capacity.ID(v.ServiceKind, v.Service), "namespace": v.Namespace, "alias": v.Alias, "rotation": v.Rotation}
		if err == nil && at.Format > 1 {
			at, err = decided(at, a, v.UID, v.ServiceUID, chartValues{})
		}
		return at, err
	},
	connection: func(o runplane.Order) any {
		ns, _ := o.Parameters["namespace"].(string)
		alias, _ := o.Parameters["alias"].(string)
		id, _ := o.Parameters["service"].(string)
		service, _ := capacity.ParseID(id)
		if ns == "" || alias == "" || service == nil || service.SecretKeys == nil {
			return nil
		}
		// The keys are those the chart of an attachment writes for the kind of the service.
		return credential{secretReference{Namespace: capacity.Lookup("namespace").ResourceName(ns), Name: "a2p-att-" + alias, Keys: slices.Clone(service.SecretKeys)}}
	},
}
