// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"encoding/json"

	"browser-bridge/internal/core"

	"github.com/google/jsonschema-go/jsonschema"
)

// The tool input schemas below started as a field-for-field mirror of the
// JSON Schemas xsschema 0.4.x derives from the zod schemas in
// src/mcp/tools/*.ts (draft-07, additionalProperties: false), extracted by
// running the TS build's own xsschema. That TS control plane is deleted
// (ADR-0012) and `src/mcp/tools/*.ts` resolves to nothing on this branch.
//
// The mirror is now deliberate rather than mechanical, and this file is the
// contract: the two parameters the extension never implemented
// (screenshot.fullPage, tab_new.auto_close) were removed here rather than
// reimplemented, so this schema has *less* than the old TS one and never
// will again. testdata/tools_list_ts.json pins the payload and records the
// divergence in its README — read that before "restoring parity", which is
// the move that puts the two phantom parameters back.

const jsonSchemaDraft07 = "http://json-schema.org/draft-07/schema#"

func float64Ptr(f float64) *float64 { return &f }

func intPtr(i int) *int { return &i }

// falseSchema marshals as JSON Schema `false` (no value validates); the
// jsonschema-go spelling of additionalProperties: false.
func falseSchema() *jsonschema.Schema { return &jsonschema.Schema{Not: &jsonschema.Schema{}} }

// objectSchema assembles the shared envelope every tool schema uses:
// type object, closed (additionalProperties false), draft-07 dialect.
// propertyOrder preserves the zod declaration order on the wire, matching
// xsschema's emission order.
func objectSchema(propertyOrder []string, required []string, properties map[string]*jsonschema.Schema) *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:                 "object",
		Properties:           properties,
		Required:             required,
		AdditionalProperties: falseSchema(),
		Schema:               jsonSchemaDraft07,
		PropertyOrder:        propertyOrder,
	}
}

// Shared property shapes.
var (
	timeoutMSProperty = &jsonschema.Schema{Type: "integer", Minimum: float64Ptr(100), Maximum: float64Ptr(120000)}
	tabIDProperty     = &jsonschema.Schema{Type: "integer", Minimum: float64Ptr(0)}
	selectorProperty  = &jsonschema.Schema{Type: "string", MinLength: intPtr(1)}
)

// withTabAndTimeout is the common tail of the selector/tab-taking schemas:
// tab_id (required) then timeout_ms (optional), both declared in the zod
// sources in that order.
func withTabAndTimeout(orderPrefix, requiredPrefix []string, properties map[string]*jsonschema.Schema) (order []string, required []string, props map[string]*jsonschema.Schema) {
	order = append(append([]string{}, orderPrefix...), "tab_id", "timeout_ms")
	required = append(append([]string{}, requiredPrefix...), "tab_id")
	props = make(map[string]*jsonschema.Schema, len(properties)+2)
	for k, v := range properties {
		props[k] = v
	}
	props["tab_id"] = tabIDProperty
	props["timeout_ms"] = timeoutMSProperty
	return order, required, props
}

func selectorTabTimeoutSchema() *jsonschema.Schema {
	order, required, props := withTabAndTimeout([]string{"selector"}, []string{"selector"}, map[string]*jsonschema.Schema{
		"selector": selectorProperty,
	})
	return objectSchema(order, required, props)
}

func tabIDTimeoutSchema() *jsonschema.Schema {
	order, required, props := withTabAndTimeout(nil, nil, nil)
	return objectSchema(order, required, props)
}

func timeoutOnlySchema() *jsonschema.Schema {
	return objectSchema([]string{"timeout_ms"}, nil, map[string]*jsonschema.Schema{
		"timeout_ms": timeoutMSProperty,
	})
}

var toolInputSchemas = domSchemas(map[string]*jsonschema.Schema{
	"list_browsers": timeoutOnlySchema(),
	"set_browser": objectSchema(
		[]string{"browserId"},
		[]string{"browserId"},
		map[string]*jsonschema.Schema{
			"browserId": {Type: "string", MinLength: intPtr(1)},
		},
	),
	"navigate": objectSchema(
		[]string{"url", "tab_id", "timeout_ms"},
		[]string{"url", "tab_id"},
		map[string]*jsonschema.Schema{
			"url":        {Type: "string", Format: "uri"},
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"go_back":    tabIDTimeoutSchema(),
	"go_forward": tabIDTimeoutSchema(),
	"refresh":    tabIDTimeoutSchema(),
	"tab_list":   timeoutOnlySchema(),
	"tab_new": objectSchema(
		[]string{"url", "active", "timeout_ms"},
		nil,
		map[string]*jsonschema.Schema{
			"url":        {Type: "string", Format: "uri"},
			"active":     {Type: "boolean"},
			"timeout_ms": timeoutMSProperty,
		},
	),
	"tab_close":  tabIDTimeoutSchema(),
	"tab_switch": tabIDTimeoutSchema(),
	"click":      selectorTabTimeoutSchema(),
	"type": objectSchema(
		[]string{"selector", "text", "submit", "tab_id", "timeout_ms"},
		[]string{"selector", "text", "tab_id"},
		map[string]*jsonschema.Schema{
			"selector":   selectorProperty,
			"text":       {Type: "string"},
			"submit":     {Type: "boolean"},
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"select": objectSchema(
		[]string{"selector", "value", "tab_id", "timeout_ms"},
		[]string{"selector", "value", "tab_id"},
		map[string]*jsonschema.Schema{
			"selector":   selectorProperty,
			"value":      {Type: "string", MinLength: intPtr(1)},
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"scroll": objectSchema(
		[]string{"x", "y", "selector", "tab_id", "timeout_ms"},
		[]string{"x", "y", "tab_id"},
		map[string]*jsonschema.Schema{
			"x":          {Type: "integer"},
			"y":          {Type: "integer"},
			"selector":   {Type: "string", MinLength: intPtr(1), Default: json.RawMessage(`"page"`)},
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"hover":    selectorTabTimeoutSchema(),
	"get_text": selectorTabTimeoutSchema(),
	"get_html": selectorTabTimeoutSchema(),
	"snapshot": objectSchema(
		[]string{"selector", "filter", "max_chars", "tab_id", "timeout_ms"},
		[]string{"tab_id"},
		map[string]*jsonschema.Schema{
			"selector":   selectorProperty,
			"filter":     {Type: "string", Enum: []any{"interactive", "full"}},
			"max_chars":  {Type: "integer", Minimum: float64Ptr(100), Maximum: float64Ptr(100000)},
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"screenshot": objectSchema(
		[]string{"tab_id", "timeout_ms"},
		[]string{"tab_id"},
		map[string]*jsonschema.Schema{
			"tab_id":     tabIDProperty,
			"timeout_ms": timeoutMSProperty,
		},
	),
	"pageinfo": tabIDTimeoutSchema(),
	"policy_status": objectSchema(
		[]string{"origin", "timeout_ms"},
		[]string{"origin"},
		map[string]*jsonschema.Schema{
			"origin":     {Type: "string", MinLength: intPtr(1)},
			"timeout_ms": timeoutMSProperty,
		},
	),
	"wait_element":    selectorTabTimeoutSchema(),
	"wait_navigation": tabIDTimeoutSchema(),
	// The memory tools (ADR-0039) take no tab and no timeout: they read the
	// store, not the browser, so there is nothing to address and nothing to
	// wait on. They are the only tools in this map with no timeout_ms, which
	// is the signal that they do not drive the browser at all — and so do not
	// pass through the extension's policy gate (ADR-0006).
	"memory_list": objectSchema(nil, nil, map[string]*jsonschema.Schema{}),
	"memory_show": objectSchema(
		[]string{"host", "url", "raw"},
		[]string{"host"},
		map[string]*jsonschema.Schema{
			"host": {Type: "string", MinLength: intPtr(1)},
			"url":  {Type: "string", Description: "The url you observed — the url a snapshot reports. It narrows the pull to one page view; omit it for every strategy the host has."},
			"raw":  {Type: "boolean"},
		},
	),
	// The batch tool carries its members rather than addressing a tab of its
	// own, so it has no tab_id and its timeout_ms is the budget for the whole
	// batch rather than for one command.
	//
	// A member's params are that command's own params and nothing else, which
	// is why the object under "params" is open: every command has a different
	// set, and a closed schema here would be a list of twenty different
	// shapes to keep in step with twenty different tools.
	"batch": objectSchema(
		[]string{"commands", "timeout_ms"},
		[]string{"commands"},
		map[string]*jsonschema.Schema{
			"commands": {
				Type:     "array",
				MinItems: intPtr(1),
				MaxItems: intPtr(core.MaxBatchCommands),
				Items: objectSchema(
					[]string{"command", "tab_id", "params"},
					[]string{"command"},
					map[string]*jsonschema.Schema{
						"command": {Type: "string", MinLength: intPtr(1)},
						"tab_id":  tabIDProperty,
						"params":  {Type: "object"},
					},
				),
			},
			"timeout_ms": timeoutMSProperty,
		},
	),
	// The cleanup tool is daemon-local: it reads and deletes files, so it
	// takes no tab and no timeout either.
	"batch_cleanup": objectSchema(
		[]string{"batch_id", "all"},
		nil,
		map[string]*jsonschema.Schema{
			"batch_id": {Type: "string", MinLength: intPtr(1)},
			"all":      {Type: "boolean"},
		},
	),
})

// Bind actions to an observation. Reads can bootstrap with null or omission.
// Ref reads are checked by the content script, which owns the binding.
func domSchemas(tools map[string]*jsonschema.Schema) map[string]*jsonschema.Schema {
	expected := &jsonschema.Schema{Type: "object", AdditionalProperties: falseSchema(), Properties: map[string]*jsonschema.Schema{
		"role": {Type: "string"}, "name": {Type: "string"}, "href": {Type: "string"}, "type": {Type: "string"},
	}}
	for _, name := range []string{"click", "type", "select", "scroll", "hover", "get_text", "get_html", "snapshot", "wait_element"} {
		s := tools[name]
		id := &jsonschema.Schema{Description: "Copy the original snapshot document_id for actions and all @e refs. Re-observe after navigation.", MinLength: intPtr(1)}
		switch name {
		case "click", "type", "select", "scroll", "hover":
			id.Type = "string"
			s.Required = append(s.Required, "document_id")
		default:
			id.Types = []string{"string", "null"}
		}
		s.PropertyOrder = append(s.PropertyOrder, "document_id", "expected")
		s.Properties["document_id"] = id
		s.Properties["expected"] = expected
	}
	tools["memory_feedback"] = objectSchema([]string{"operation_id", "outcome", "purpose"}, []string{"operation_id", "outcome"}, map[string]*jsonschema.Schema{
		"operation_id": {Type: "string", Description: "operation_id returned by a single snapshot, get_text or get_html call"},
		"outcome":      {Type: "string", Enum: []any{"success", "invalid", "not_applicable", "unknown"}},
		"purpose": {
			Type:        "string",
			Description: "Generic purpose for a new strategy (1-64 letters including Chinese, digits, spaces and ordinary punctuation; no page text, names, accounts, URLs, IDs or markup)",
		},
	})
	tools["memory_search"] = objectSchema([]string{"host", "url", "query"}, []string{"host"}, map[string]*jsonschema.Schema{
		"host":  {Type: "string"},
		"url":   {Type: "string", Description: "The url you observed — the url a snapshot reports."},
		"query": {Type: "string"},
	})
	for _, name := range []string{"snapshot", "get_html", "get_text"} {
		s := tools[name]
		s.Required = []string{"tab_id"}
		s.Properties["recall_id"] = &jsonschema.Schema{Type: "string", MinLength: intPtr(1)}
		s.PropertyOrder = append(s.PropertyOrder, "recall_id")
	}
	return tools
}
