package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"path"
	"reflect"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// cacheExecution is about the Application that makes the Application of the cache: a2p-caches.
// What that one then installs is the reconciliation. It is the execution of every kind whose
// Capacity is an Application of its own: the parent applies the directory of the kind and has
// its name, as a2p-redis for platform/a2p-redis (platform/apps/).
func cacheExecution(ctx context.Context, s *Server, log *slog.Logger, t *target, accepted string) (capacity.Execution, string, error) {
	return delivered(ctx, s, log, t, accepted, path.Base(t.kind.Directory()), "Application", "argocd")
}

// cacheApplication is what the server looks at in the Application of a cache, or of another
// kind that is observed like one. A source is compared whole, so that a field added by hand
// is a difference.
type cacheApplication struct {
	Metadata struct {
		Annotations       map[string]string `json:"annotations"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
	} `json:"metadata"`
	Spec struct {
		Source any `json:"source"`
	} `json:"spec"`
	Status struct {
		Sync struct {
			Status     string `json:"status"`
			ComparedTo struct {
				Source any `json:"source"`
			} `json:"comparedTo"`
		} `json:"sync"`
		Health struct {
			Status string `json:"status"`
		} `json:"health"`
		Conditions     []applicationCondition `json:"conditions"`
		OperationState struct {
			Phase     string `json:"phase"`
			Message   string `json:"message"`
			Operation struct {
				Sync struct {
					// Resources are those of an operation that synchronizes some only, as a repair.
					Resources []any `json:"resources"`
					// These two, which an operator can ask for, run no job either.
					DryRun       bool `json:"dryRun"`
					SyncStrategy struct {
						Apply any `json:"apply"`
					} `json:"syncStrategy"`
				} `json:"sync"`
			} `json:"operation"`
			SyncResult struct {
				Source    any              `json:"source"`
				Resources []syncedResource `json:"resources"`
			} `json:"syncResult"`
		} `json:"operationState"`
	} `json:"status"`
}

// cacheResources are the Application and the namespace it installs.
func cacheResources(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource {
	name := t.kind.ResourceName(t.name)
	application, _, _ := observeApplication(ctx, s, log, t)
	var ns object
	namespace := s.observe(ctx, log, t, "Namespace", name, "/api/v1/namespaces/"+name, &ns, func() bool { return ns.Status.Phase == "Active" })
	namespace.Owned = true
	return []capacity.Resource{application, namespace}
}

// observeApplication reads the Application of a Capacity that is one, and judges it as a
// cache's. The source that the Application must have is that of the file a2p writes for the
// Capacity.
func observeApplication(ctx context.Context, s *Server, log *slog.Logger, t *target) (application capacity.Resource, app cacheApplication, desired any) {
	name := t.kind.ResourceName(t.name)
	var file struct {
		Spec struct {
			Source any `json:"source"`
		} `json:"spec"`
	}
	if content, err := t.kind.Render(t.name, t.owner, t.parameters); err == nil {
		_ = json.Unmarshal(content, &file) // of what was just written
	}
	desired = file.Spec.Source
	application = s.observe(ctx, log, t, "Application", name, applicationPath(name), &app, func() bool {
		return app.Metadata.DeletionTimestamp == "" && reflect.DeepEqual(app.Spec.Source, desired) &&
			app.Metadata.Annotations[capacity.OwnerAnnotation] == t.owner
	})
	if application.State == capacity.Matching {
		application.Health, application.Message = app.health(desired, t.kind.Name)
	}
	return application, app, desired
}

// health applies the table of the design of add-capacity-argocd to an Application that is as
// desired, first match first. The messages name the kind.
func (a cacheApplication) health(desired any, kind string) (capacity.Health, string) {
	status := a.Status
	if !reflect.DeepEqual(status.Sync.ComparedTo.Source, desired) {
		return capacity.Pending, "Argo CD has not looked at the " + kind + " since its last change."
	}
	if status.Sync.Status == "Synced" && status.Health.Status == "Healthy" {
		return capacity.Working, ""
	}
	for _, c := range status.Conditions {
		if strings.HasSuffix(c.Type, "Error") {
			return capacity.Broken, "Argo CD: " + c.Message
		}
	}
	operation := status.OperationState
	failed := operation.Phase == "Failed" || operation.Phase == "Error"
	// The last operation can still be that of the previous values.
	if status.Sync.Status != "Synced" && reflect.DeepEqual(operation.SyncResult.Source, desired) {
		for _, r := range operation.SyncResult.Resources { // Argo CD retries for minutes before it calls the operation failed
			if r.Status == "SyncFailed" {
				return capacity.Broken, "Argo CD: " + r.Message
			}
		}
		if failed {
			return capacity.Broken, "Argo CD: " + operation.Message
		}
	}
	if status.Health.Status == "Degraded" {
		return capacity.Broken, "Argo CD reports the " + kind + " as Degraded: its pod did not start in time."
	}
	return capacity.Pending, "Argo CD is installing the " + kind + ": " + status.Sync.Status + ", " + status.Health.Status + "."
}
