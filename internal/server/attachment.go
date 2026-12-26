package server

import (
	"context"
	"log/slog"
	"reflect"

	"github.com/chussenot/a2p/internal/capacity"
)

// attachmentRepaired is what an attachment says after Argo CD repaired a resource of it: such
// an operation runs no job, so the Secret can be empty (ADR-0014).
const attachmentRepaired = "Argo CD repaired this attachment without delivering its credential: request another rotation"

// attachmentResources is the Application of an attachment, alone: the Secret is never read.
// With the execution, which reads a2p-attachments as that of a cache reads a2p-caches, an
// observation costs two calls to Kubernetes.
func attachmentResources(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource {
	application, app, desired := observeApplication(ctx, s, log, t)
	// The first rule: what the rules of a cache give, unless that is ready.
	if application.State == capacity.Matching && application.Health == capacity.Working {
		application.Health, application.Message = app.delivered(desired)
	}
	return []capacity.Resource{application}
}

// delivered applies the rules of the design of add-redis-service that come after those of a
// cache, first match first, to an Application that Argo CD reports as synchronised and
// healthy: it is so while the job that delivers the credential runs, and after a repair that
// ran none. Only a whole operation that succeeded for the desired source is the evidence.
func (a cacheApplication) delivered(desired any) (capacity.Health, string) {
	operation := a.Status.OperationState
	sync := operation.Operation.Sync
	said := "Argo CD: " + operation.Message
	switch {
	case operation.Phase == "Running" || operation.Phase == "Terminating": // its retries included
		return capacity.Pending, said
	case len(sync.Resources) > 0 || sync.DryRun || sync.SyncStrategy.Apply != nil: // whether it succeeded or failed
		return capacity.Broken, attachmentRepaired
	case operation.Phase == "Failed" || operation.Phase == "Error":
		return capacity.Broken, said
	case operation.Phase == "Succeeded" && reflect.DeepEqual(operation.SyncResult.Source, desired):
		return capacity.Working, ""
	}
	return capacity.Pending, "Argo CD has not delivered the credential of this rotation yet."
}
