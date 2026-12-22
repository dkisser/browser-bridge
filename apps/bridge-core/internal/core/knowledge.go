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
//
// It carries the learning plumbing and nothing else (ADR-0064): an
// operation id, whether the read could be remembered, why, and the prompt
// that asks. It does not carry recommendations — a snapshot returns
// observation, and site knowledge is pulled, never pushed.
type LearningInfo struct {
	OperationID string `json:"operationId,omitempty"`
	Eligibility string `json:"learningEligibility,omitempty"`
	Reason      string `json:"learningReason,omitempty"`
	Opportunity string `json:"learningOpportunity,omitempty"`
	// Memory is the landing's memory pointer (ADR-0064): this host has
	// learned read strategies, and here is how to pull them. It is a pointer
	// to a pull, never the strategies themselves.
	Memory *MemoryPointer `json:"memory,omitempty"`
}

// MemoryPointer is the fixed-shape pointer a landing carries when the host has
// learned read strategies.
//
// It says two things and holds nothing else: the host has learned something,
// and this is how to pull it. It generalises ADR-0034's guide pointer from
// guides to all memory. The strategies themselves are never carried here — a
// landing that handed them over would be handing a claim about the site over
// inside a result the agent was about to trust as an observation.
type MemoryPointer struct {
	Host string `json:"host"`
	// Strategies is how many read strategies the host has.
	Strategies int `json:"strategies"`
	// Pull is the call that fetches them.
	Pull string `json:"pull"`
	// Guide is true when a human-written site guide exists for the host.
	Guide bool `json:"guide,omitempty"`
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
	// LandingPointer is the memory pointer a landing carries. It is nil when
	// the host has nothing learned, so a landing that says nothing is the
	// normal case rather than an empty section.
	LandingPointer(command, host string, tabID int) *MemoryPointer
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
		delete(cmd.Params, "_recall")
		delete(cmd.Params, "_scope_host")
		delete(cmd.Params, "_scope_path")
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
			// The observation the read reports back. It says where the tab
			// is and whether the target matched, and it is the evidence the
			// learning path and the recall's applicability both rest on.
			forwarded.Params["_observe"] = true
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

func (r *Router) withKnowledge(raw json.RawMessage, call pendingCall) json.RawMessage {
	hook, ok := r.mem.(KnowledgeHook)
	if !ok {
		return raw
	}
	var p ResponsePayload
	if json.Unmarshal(raw, &p) != nil {
		return raw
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
		obs.Fallback = call.continuation
		p.Learning = hook.FinishRead(*call.read, obs, p)
	} else if IsLandingCommand(call.command) && p.Status == "ok" {
		// The landing carries the memory pointer: one fixed shape saying
		// this host has learned read strategies and how to pull them. It
		// never carries the strategies (ADR-0064).
		tab := LandedTabID(call.command, p, call.tabID)
		if pointer := hook.LandingPointer(call.command, LandingHost(p), tab); pointer != nil {
			p.Learning = &LearningInfo{Memory: pointer}
		}
	}
	if p.Learning == nil && call.read == nil {
		return raw
	}
	data, _ := json.Marshal(p)
	return data
}
