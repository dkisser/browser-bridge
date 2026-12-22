// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"errors"
)

// Read learning eligibility (ADR-0062). Computed by the service in FinishRead
// with the same predicate MemoryRequest enforces on feedback.
const (
	EligibilityCandidate  = "candidate"
	EligibilityRecallOnly = "recall_only"
	EligibilityNone       = "none"
)

// LearningInfo travels to adapters only. It is never accepted from page data.
type LearningInfo struct {
	OperationID     string           `json:"operationId,omitempty"`
	Eligibility     string           `json:"learningEligibility,omitempty"`
	Reason          string           `json:"learningReason,omitempty"`
	Opportunity     string           `json:"learningOpportunity,omitempty"`
	Recommendations []Recommendation `json:"recommendations,omitempty"`
}

// MemoryErrorDetail is the structured half of a memory failure on the wire,
// mirroring Denied for policy rejections. Code and Reason are stable,
// page-free identifiers; Hint tells the agent what to do next.
type MemoryErrorDetail struct {
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

// MemoryError carries a stable code, an optional safe reason and a next step.
// Message and Hint must never quote page content, raw selectors or purposes.
type MemoryError struct {
	Code    string
	Reason  string
	Message string
	Hint    string
}

func (e *MemoryError) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

func (e *MemoryError) detail() *MemoryErrorDetail {
	return &MemoryErrorDetail{Code: e.Code, Reason: e.Reason, Hint: e.Hint}
}

type Recommendation struct {
	ID       string `json:"recallId,omitempty"`
	Command  string `json:"command"`
	Purpose  string `json:"purpose"`
	Status   string `json:"status"`
	Selector string `json:"selector"`
}

type Observation struct {
	// Only the router can identify the first and second legs of auto.
	Probe     bool   `json:"-"`
	Fallback  bool   `json:"-"`
	Landmarks string `json:"landmarks"`
	Document  string `json:"document"`
	View      string `json:"view"`
	URL       string `json:"url"`
	Matched   bool   `json:"matched"`
}
type KnowledgeHook interface {
	MemoryRequest(CommandPayload) (any, error)
	ResolveRead(*CommandPayload) error
	FinishRead(CommandPayload, Observation, ResponsePayload) *LearningInfo
	LandingAdvice(string, int, string) []Recommendation
}

func IsReadCommand(name string) bool {
	return name == "snapshot" || name == "gethtml" || name == "gettext"
}

// Intercept feedback before dispatch. A missing service or invalid recall must
// never turn into an unscoped read on the extension.
func (r *Router) prepareKnowledge(e *Envelope, call *pendingCall, sender TextSender) bool {
	hook, _ := r.mem.(KnowledgeHook)
	local := call.command == "memory:feedback" || call.command == "memory:search"
	if !local && !IsReadCommand(call.command) {
		return false
	}
	var cmd CommandPayload
	if json.Unmarshal(e.Payload, &cmd) != nil {
		return false
	}
	if cmd.Params == nil {
		cmd.Params = map[string]any{}
	}
	_, recall := cmd.Params["recallId"]
	_, wrongKey := cmd.Params["recall_id"]
	if hook == nil && !local && !recall && !wrongKey {
		return false
	}
	var err error
	var out any
	switch {
	case wrongKey:
		err = errors.New("use recallId on the wire")
	case hook == nil:
		err = errors.New("memory unavailable")
	case local:
		out, err = hook.MemoryRequest(cmd)
	default:
		delete(cmd.Params, "_view")
		delete(cmd.Params, "_landmarks")
		delete(cmd.Params, "_observe")
		delete(cmd.Params, "_context")
		if !recall && cmd.Command == "snapshot" && cmd.Params["filter"] == "auto" {
			delete(cmd.Params, "filter")
		}
		if recall {
			err = hook.ResolveRead(&cmd)
		}
		if err == nil {
			call.read = &cmd
			forwarded := cmd
			forwarded.Params = make(map[string]any, len(cmd.Params)+1)
			for k, v := range cmd.Params {
				if k != "recallId" {
					forwarded.Params[k] = v
				}
			}
			forwarded.Params["_observe"] = true
			if cmd.Command == "snapshot" && !recall && cmd.Params["selector"] == nil && cmd.Params["filter"] == nil {
				forwarded.Params["_context"] = true
				call.probe = true
			}
			e.Payload, err = json.Marshal(forwarded)
			if err == nil {
				return false
			}
		}
	}
	p := ResponsePayload{Status: "ok"}
	if err == nil {
		p.Data, err = json.Marshal(out)
	}
	if err != nil {
		p = ResponsePayload{Status: "error", Error: "memory_error", Message: err.Error()}
		var me *MemoryError
		if errors.As(err, &me) {
			p.Error = me.Code
			p.Message = me.Error()
			p.Memory = me.detail()
		}
	}
	raw, _ := json.Marshal(p)
	text, _ := Encode(TypeResponse, raw, e.ID, e.BrowserID)
	sender.Send(text)
	return true
}

func (r *Router) withKnowledge(raw json.RawMessage, call pendingCall) (json.RawMessage, string) {
	hook, ok := r.mem.(KnowledgeHook)
	if !ok {
		return raw, ""
	}
	var p ResponsePayload
	if json.Unmarshal(raw, &p) != nil {
		return raw, ""
	}
	p.Learning = nil
	if call.read != nil {
		var fields map[string]json.RawMessage
		var obs Observation
		if json.Unmarshal(p.Data, &fields) == nil && fields["_memory"] != nil {
			_ = json.Unmarshal(fields["_memory"], &obs)
			delete(fields, "_memory")
			p.Data, _ = json.Marshal(fields)
		}
		obs.Probe = call.probe && p.Status == "ok" && string(fields["mode"]) == `"context"`
		obs.Fallback = call.continuation
		if obs.Probe {
			var meta SnapshotResult
			if json.Unmarshal(p.Data, &meta) != nil || meta.DocumentID == "" || meta.DocumentID != obs.Document || meta.URL != obs.URL {
				data, _ := json.Marshal(ResponsePayload{Status: "error", Error: "invalid_context", Message: "Inconsistent snapshot document identity"})
				return data, ""
			}
		}
		p.Learning = hook.FinishRead(*call.read, obs, p)
		// Older extensions answer with a tree directly. A successful probe
		// without a verified match needs one document-bound tree request.
		if obs.Probe && p.Learning == nil {
			return nil, obs.Document
		}
	} else if IsLandingCommand(call.command) && p.Status == "ok" {
		tab := LandedTabID(call.command, p, call.tabID)
		var landing struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(p.Data, &landing)
		if tips := hook.LandingAdvice(LandingHost(p), tab, landing.URL); len(tips) > 0 {
			p.Learning = &LearningInfo{Recommendations: tips}
		}
	}
	if p.Learning == nil && call.read == nil {
		return raw, ""
	}
	data, _ := json.Marshal(p)
	return data, ""
}
