package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

type pastRequest struct {
	ID                 string              `json:"id"`
	Action             string              `json:"action"`
	Status             string              `json:"status"`
	Reason             string              `json:"reason,omitempty"`
	RequestedAt        string              `json:"requested_at"`
	RequestedBy        string              `json:"requested_by"`
	Parameters         capacity.Parameters `json:"parameters,omitempty"`
	PreviousParameters capacity.Parameters `json:"previous_parameters,omitempty"`
	PolicyVersion      int                 `json:"policy_version,omitempty"`
	CorrelationID      string              `json:"correlation_id,omitempty"`
	Change             *pastChange         `json:"change,omitempty"`
	Execution          *pastExecution      `json:"execution,omitempty"`
}

type pastChange struct {
	Number      int    `json:"number"`
	URL         string `json:"url"`
	SubmittedAt string `json:"submitted_at"`
	DecidedAt   string `json:"decided_at,omitempty"`
}

type pastExecution struct {
	Pipeline int    `json:"pipeline"`
	URL      string `json:"url"`
}

type pastEvent struct {
	ID      int64   `json:"id"`
	At      string  `json:"at"`
	Type    string  `json:"type"`
	Source  string  `json:"source"`
	Request *string `json:"request,omitempty"`
	From    *string `json:"from,omitempty"`
	To      *string `json:"to,omitempty"`
	pastEvidence
}

// pastEvidence is what the agent may read of the data of an event.
type pastEvidence struct {
	Reason     string               `json:"reason,omitempty"`
	Conditions []capacity.Condition `json:"conditions,omitempty"`
	Resources  []capacity.Resource  `json:"resources,omitempty"`
}

// history gives an agent what became of its own requests. It leaves out who decided in GitLab.
func (s *Server) history(ctx context.Context, r request) (answer, error) {
	limit, before := 50, int64(math.MaxInt64)
	if q := r.URL.Query(); q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 100 {
			return answer{}, &ucp.Error{Status: http.StatusBadRequest, Code: "invalid_request", Content: "limit must be a whole number from 1 to 100."}
		}
		limit = n
	}
	if q := r.URL.Query(); q.Has("before") {
		n, err := strconv.ParseInt(q.Get("before"), 10, 64)
		if err != nil || n < 1 {
			return answer{}, &ucp.Error{Status: http.StatusBadRequest, Code: "invalid_request", Content: "before must be the next of the page before."}
		}
		before = n
	}
	k, name := capacity.ParseID(r.PathValue("id"))
	if k == nil {
		return answer{}, errNotFound
	}
	asked, happened, err := store.AgentHistory(ctx, s.database, r.agent.ID, k.Name, name, before, limit+1)
	if err != nil {
		return answer{}, databaseError(err)
	}
	if len(asked) == 0 {
		return answer{}, errNotFound
	}
	body := map[string]any{"id": capacity.ID(k.Name, name)}
	if len(happened) > limit {
		happened = happened[:limit]
		body["next"] = happened[limit-1].ID
	}
	requests, events := []pastRequest{}, []pastEvent{}
	for i := range asked {
		requests = append(requests, describeRequest(&asked[i]))
	}
	for _, e := range happened {
		past := pastEvent{ID: e.ID, At: timestamp(e.At), Type: e.Type, Source: e.Source, Request: e.RequestID, From: e.PreviousState, To: e.NewState}
		_ = json.Unmarshal(e.Data, &past.pastEvidence) // an event without data has no more to say
		events = append(events, past)
	}
	body["requests"], body["events"] = requests, events
	return answer{status: http.StatusOK, body: map[string]any{"history": body}}, nil
}

func describeRequest(r *store.Request) pastRequest {
	past := pastRequest{
		ID: r.ID, Action: r.Action, Status: r.Status, Reason: r.Reason, RequestedAt: timestamp(r.CreatedAt), RequestedBy: "agent",
		Parameters: r.Parameters, PreviousParameters: r.PreviousParameters, PolicyVersion: r.PolicyVersion, CorrelationID: r.CorrelationID,
	}
	if r.ActorType == "administrator" {
		past.RequestedBy = "administrator"
	}
	if r.MergeRequest != 0 && r.SubmittedAt != nil {
		past.Change = &pastChange{Number: r.MergeRequest, URL: r.MergeRequestURL, SubmittedAt: timestamp(*r.SubmittedAt)}
		if r.DecidedAt != nil {
			past.Change.DecidedAt = timestamp(*r.DecidedAt)
		}
	}
	if r.PipelineID != 0 {
		past.Execution = &pastExecution{r.PipelineID, r.PipelineURL}
	}
	return past
}
