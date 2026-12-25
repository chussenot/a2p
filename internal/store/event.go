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
		INSERT INTO event (type, category, actor_type, actor_id, recorded_by, agent_id, source, previous_state, new_state, data)
		VALUES ($1, 'administration', 'administrator', session_user, session_user, $2, 'a2p', NULLIF($3, ''), NULLIF($4, ''), $5)`,
		eventType, agentID, from, to, data)
	return err
}
