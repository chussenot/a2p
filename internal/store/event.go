package store

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"github.com/jackc/pgx/v5"
)

// The types of the events of the category administration.
const (
	AgentCreated       = "agent.created"
	AgentImported      = "agent.imported"
	AgentUpdated       = "agent.updated"
	AgentSuspended     = "agent.suspended"
	AgentReactivated   = "agent.reactivated"
	AgentRevoked       = "agent.revoked"
	PolicyChanged      = "policy.changed"
	CredentialCreated  = "credential.created"
	CredentialExpiring = "credential.expiring"
	CredentialRevoked  = "credential.revoked"
	CapacityImported   = "capacity.imported"
	RequestImported    = "request.imported"
	// Of a reader: their data names it, and they have no agent.
	ReaderCreated           = "reader.created"
	ReaderCredentialCreated = "reader.credential_created"
	ReaderRevoked           = "reader.revoked"
)

// The types of the events of a request and of its Capacity.
const (
	RequestAccepted       = "request.accepted"
	RequestBranchCreated  = "request.branch_created"
	RequestSubmitted      = "request.submitted"
	RequestDeliveryFailed = "request.delivery_failed"
	RequestNotSubmitted   = "request.not_submitted"
	RequestMerged         = "request.merged"
	RequestRejected       = "request.rejected"
	RequestReopened       = "request.reopened"
	RequestConflict       = "request.conflict"
	RequestSuperseded     = "request.superseded"
	RequestSucceeded      = "request.succeeded"
	RequestFailed         = "request.failed"
	CapacityPhaseChanged  = "capacity.phase_changed"
	CapacityObserved      = "capacity.observed"
	DesiredStateChanged   = "desired_state.changed"
	CapacityEnded         = "capacity.ended"
	CapacityRevived       = "capacity.revived"
)

// The categories of these events: who says it.
const (
	administration      = "administration"
	intent              = "intent"
	gitlabWrite         = "gitlab_write"
	gitlabObservation   = "gitlab_observation"
	providerObservation = "provider_observation"
	lifecycle           = "lifecycle"
)

// Event is one line of the history. PostgreSQL sets RecordedBy to the login that wrote it.
type Event struct {
	ID            int64          `json:"id"`
	At            time.Time      `json:"at"`
	Type          string         `json:"type"`
	Category      string         `json:"category"`
	ActorType     string         `json:"actor_type"`
	ActorID       string         `json:"actor_id"`
	RecordedBy    string         `json:"recorded_by"`
	AgentID       *string        `json:"agent_id,omitzero"`
	CapacityUID   *string        `json:"capacity_uid,omitzero"`
	RequestID     *string        `json:"request_id,omitzero"`
	CorrelationID *string        `json:"correlation_id,omitzero"`
	Source        string         `json:"source"`
	PreviousState *string        `json:"previous_state,omitzero"`
	NewState      *string        `json:"new_state,omitzero"`
	Outcome       *string        `json:"outcome,omitzero"`
	ErrorClass    *string        `json:"error_class,omitzero"`
	Data          jsontext.Value `json:"data,omitzero"`
}

const eventColumns = `id, at, type, category, actor_type, actor_id, recorded_by, agent_id, capacity_uid, request_id,
	correlation_id, source, previous_state, new_state, outcome, error_class, data`

// change is the data of an act of administration.
type change struct {
	CredentialID string `json:"credential_id,omitempty"`
	Before       any    `json:"before"`
	After        any    `json:"after"`
}

// administered records an act of the administrator who is connected, in its transaction. A
// state that did not change is empty.
func administered(ctx context.Context, tx pgx.Tx, agentID, eventType, from, to string, data *change) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO event (type, category, actor_type, actor_id, agent_id, source, previous_state, new_state, data)
		VALUES ($1, 'administration', 'administrator', session_user, $2, 'a2p', NULLIF($3, ''), NULLIF($4, ''), $5)`,
		eventType, agentID, from, to, data)
	return err
}

// act is an event of a request. An intent is that of who made the request. For the others an empty user means whoever is connected, the server or an
// administrator who imports, else it is who decided in GitLab. An empty source is GitLab's for what
// was observed there, else a2p itself.
type act struct {
	eventType, category string
	user, source        string
	from, to            string
	errorClass          string
	data                any
}

// recorded adds an event to the history of a request, in the transaction of what it describes.
func (r *Request) recorded(ctx context.Context, tx pgx.Tx, e act) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO event (type, category, actor_type, actor_id, agent_id, capacity_uid, request_id, correlation_id,
		                   source, previous_state, new_state, error_class, data)
		VALUES ($1::text, $2::text, CASE WHEN $2 = 'intent' THEN $13 WHEN $3 <> '' THEN 'gitlab_user'
		                                 WHEN pg_has_role(session_user, 'a2p_admin', 'MEMBER') THEN 'administrator' ELSE 'server' END,
		        CASE WHEN $2 = 'intent' THEN $14 WHEN $3 = '' THEN session_user ELSE $3 END, $4, $5, NULLIF($6, ''), NULLIF($7, ''),
		        CASE WHEN $12 <> '' THEN $12 WHEN $2 = 'gitlab_observation' THEN 'gitlab' ELSE 'a2p' END, NULLIF($8, ''), NULLIF($9, ''), NULLIF($10, ''), $11)`,
		e.eventType, e.category, e.user, r.AgentID, r.CapacityUID, r.ID, r.CorrelationID, e.from, e.to, e.errorClass, e.data, e.source, r.ActorType, r.ActorID)
	return err
}
