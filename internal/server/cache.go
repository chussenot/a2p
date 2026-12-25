package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// cacheExecution is about a2p-caches, which makes the Application of the cache. What that
// one then installs is the reconciliation.
func cacheExecution(ctx context.Context, s *Server, log *slog.Logger, t *target, accepted string) (capacity.Execution, string, error) {
	return delivered(ctx, s, log, t, accepted, "a2p-caches", "Application", "argocd")
}

// cacheApplication is what the server looks at in the Application of a cache. A source is
// compared whole, so that a field added by hand is a difference.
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
			Phase      string `json:"phase"`
			Message    string `json:"message"`
			SyncResult struct {
				Source    any              `json:"source"`
				Resources []syncedResource `json:"resources"`
			} `json:"syncResult"`
		} `json:"operationState"`
	} `json:"status"`
}

func cacheResources(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource {
	name := t.kind.ResourceName(t.name)
	var desired any
	if content, err := json.Marshal(capacity.CacheSource(t.name, t.owner, t.parameters)); err == nil {
		_ = json.Unmarshal(content, &desired) // of what was just written
	}
	var app cacheApplication
	application := s.observe(ctx, log, t, "Application", name, applicationPath(name), &app, func() bool {
		return app.Metadata.DeletionTimestamp == "" && reflect.DeepEqual(app.Spec.Source, desired) &&
			app.Metadata.Annotations[capacity.OwnerAnnotation] == t.owner
	})
	if application.State == capacity.Matching {
		application.Health, application.Message = app.health(desired)
	}
	var ns object
	namespace := s.observe(ctx, log, t, "Namespace", name, "/api/v1/namespaces/"+name, &ns, func() bool { return ns.Status.Phase == "Active" })
	namespace.Owned = true
	return []capacity.Resource{application, namespace}
}

// health applies the table of the design of add-capacity-argocd to an Application that is as
// desired, first match first.
func (a cacheApplication) health(desired any) (capacity.Health, string) {
	status := a.Status
	if !reflect.DeepEqual(status.Sync.ComparedTo.Source, desired) {
		return capacity.Pending, "Argo CD has not looked at the cache since its last change."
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
		return capacity.Broken, "Argo CD reports the cache as Degraded: its pod did not start in time."
	}
	return capacity.Pending, "Argo CD is installing the cache: " + status.Sync.Status + ", " + status.Health.Status + "."
}
