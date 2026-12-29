package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

// This file has every difference between what the versions of the capability say of the same thing (ADR-0016,
// ADR-0023). Beside it, a version only decides which kinds and which outcomes there are. An answer of a former
// version never changes.

// neutral says whether a version names no engine.
func neutral(version string) bool { return version >= ucp.Version20270101 }

// kindIn is a kind as an agent reads it. engine, plans and clouds are those that this agent would get.
func kindIn(version string, k *capacity.Kind, engine string, parameters []capacity.Parameter, plans []capacity.OfferedPlan, clouds []capacity.Cloud) map[string]any {
	if !neutral(version) {
		// What 2026-12-25 added is absent from an answer of a former version.
		added := version >= ucp.Version20261225
		if !added {
			for i := range parameters {
				parameters[i].Values, parameters[i].Immutable = nil, false
			}
		}
		d := map[string]any{"kind": k.Name, "description": k.Description, "provisioner": engine, "parameters": parameters}
		if added && k.ConnectsBy == "attachment" {
			d["attachable"] = true
		}
		return d
	}
	type parameter struct {
		capacity.Parameter
		Plans []capacity.OfferedPlan `json:"plans,omitempty"`
	}
	if plans = slices.Clone(plans); len(clouds) > 1 { // else the description of the kind has it
		for i := range plans {
			plans[i].Description += " Its interface is " + plans[i].Interface + "."
		}
	}
	described := make([]parameter, len(parameters))
	for i, p := range parameters {
		if described[i].Parameter = p; p.Name == "plan" {
			described[i].Description, described[i].Plans = "The plan, which cannot be changed afterwards.", plans
		}
	}
	d := map[string]any{"kind": k.Name, "description": k.Description, "parameters": described}
	var connections []string
	for _, c := range clouds {
		if len(c.Attributes) > 0 {
			connections = append(connections, fmt.Sprintf("the interface %s and the attributes %s", c.Interface, listed(c.Attributes)))
		}
	}
	if connections != nil {
		d["description"] = k.Description + " Its connection has " + strings.Join(connections, ", or ") + "."
	}
	if k.ConnectsBy != "" {
		d["connects_by"] = k.ConnectsBy
	}
	return d
}

// listed is "a", "a and b" or "a, b and c".
func listed(words []string) string {
	last := len(words) - 1
	if last < 1 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:last], ", ") + " and " + words[last]
}

// reasonIn translates the reasons that name a system.
func reasonIn(version, reason string) string {
	switch {
	case !neutral(version):
	case reason == "kubernetes_unavailable":
		return "provider_unavailable"
	case reason == gitlabRefused:
		return "change_refused"
	}
	return reason
}

// conditionsIn are conditions, without the system that each was read from when the version names none.
func conditionsIn(version string, all []capacity.Condition) any {
	if !neutral(version) {
		return all
	}
	type condition struct {
		Type    string `json:"type"`
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	said := make([]condition, len(all))
	for i, c := range all {
		said[i] = condition{c.Type, c.Status, reasonIn(version, c.Reason), c.Message}
	}
	return said
}

// connectionIn is what a Capacity is used with, or nil: from 2027-01-01 on as the module says it, in 2026-12-25 one
// of two closed forms. A connection that fits neither is of a kind that this version does not have.
func connectionIn(version string, c *runplane.Connection) any {
	type address struct {
		Host any `json:"host"`
		Port any `json:"port"`
	}
	type credential struct {
		Secret *runplane.Secret `json:"secret"`
	}
	switch {
	case c == nil || version < ucp.Version20261225:
		return nil
	case neutral(version):
		return c
	case c.Secret != nil:
		return credential{c.Secret}
	case len(c.Attributes) == 2 && c.Attributes["host"] != nil && c.Attributes["port"] != nil:
		return address{c.Attributes["host"], c.Attributes["port"]}
	}
	return nil
}

// executionIn is what executed a request, or nil while nothing is known of it: before 2027-01-01 only a pipeline
// can be said.
func executionIn(version string, r *store.Request) any {
	switch {
	case neutral(version) && r.RunID != "":
		e := map[string]any{"id": r.RunID}
		if r.RunBeganAt != nil {
			e["began_at"] = timestamp(*r.RunBeganAt)
		}
		if r.RunEndedAt != nil {
			e["ended_at"] = timestamp(*r.RunEndedAt)
		}
		return e
	case r.PipelineID == 0:
		return nil
	case neutral(version): // of before runs were recorded
		return map[string]any{"id": fmt.Sprint(r.PipelineID)}
	}
	return map[string]any{"pipeline": r.PipelineID, "url": r.PipelineURL}
}

// eventIn is an event of the history, and whether it has something to say in this version. Its data has more than the
// agent may read.
func eventIn(version string, e *store.Event) (past pastEvent, says bool) {
	past = pastEvent{ID: e.ID, At: timestamp(e.At), Type: e.Type, Request: e.RequestID, From: e.PreviousState, To: e.NewState}
	var data struct {
		Reason     string               `json:"reason"`
		Conditions []capacity.Condition `json:"conditions"`
		Resources  []capacity.Resource  `json:"resources"`
	}
	_ = json.Unmarshal(e.Data, &data) // an event without data has no more to say
	past.Reason = reasonIn(version, data.Reason)
	if len(data.Conditions) > 0 {
		past.Conditions = conditionsIn(version, data.Conditions)
	}
	if neutral(version) {
		return past, len(data.Resources) == 0 || e.PreviousState != nil || e.NewState != nil || past.Reason != "" || past.Conditions != nil
	}
	past.Source, past.Resources = &e.Source, data.Resources
	return past, true
}
