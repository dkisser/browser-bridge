// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMemoryFeedbackErrorJSONAndHumanOutput(t *testing.T) {
	payload := `{"status":"error","error":"invalid_purpose","message":"purpose may only contain letters (including Chinese), digits, spaces and ordinary sentence punctuation (no @, #, URLs, markup or selectors). Retry the same operationId with a generic purpose such as \"Read first conversation\".","memory":{"code":"invalid_purpose","reason":"disallowed_characters","hint":"Retry the same operationId with a generic purpose such as \"Read first conversation\"."}}`
	params := map[string]any{"operationId": "op_1", "outcome": "success", "purpose": "Read alice@example.com"}

	url, done := fakeBridge(t, serveCommand("memory:feedback", 0, params, payload))
	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "--json", "memory", "feedback", "op_1", "success", "--purpose", "Read alice@example.com")
	if !errors.Is(err, ErrReported) || stderr != "" {
		t.Fatalf("err=%v stderr=%q", err, stderr)
	}
	var obj map[string]any
	if uerr := json.Unmarshal([]byte(stdout), &obj); uerr != nil {
		t.Fatalf("stdout %q: %v", stdout, uerr)
	}
	hint, _ := obj["hint"].(string)
	if obj["error"] != "invalid_purpose" || obj["reason"] != "disallowed_characters" || !strings.Contains(hint, "same operationId") {
		t.Fatalf("unexpected JSON error: %s", stdout)
	}
	requireServed(t, done)

	url, done = fakeBridge(t, serveCommand("memory:feedback", 0, params, payload))
	_, stderr, err = runCLI(t, "--server", url, "--browser", "b-1", "memory", "feedback", "op_1", "success", "--purpose", "Read alice@example.com")
	if !errors.Is(err, ErrReported) || !strings.HasPrefix(stderr, "Error: purpose may only contain") || !strings.Contains(stderr, "same operationId") {
		t.Fatalf("err=%v stderr=%q", err, stderr)
	}
	requireServed(t, done)
}

func TestReadLearningEligibilityOutput(t *testing.T) {
	payload := `{"status":"ok","data":{"html":"<tr>row</tr>"},"learning":{"operationId":"op_1","learningEligibility":"candidate","learningReason":"structural_css"}}`
	params := map[string]any{"selector": `tr[role="row"]`}

	url, done := fakeBridge(t, serveCommand("gethtml", 3, params, payload))
	stdout, _, err := runCLI(t, "--server", url, "--browser", "b-1", "--tab", "3", "--json", "gethtml", `tr[role="row"]`)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	var obj map[string]any
	if uerr := json.Unmarshal([]byte(stdout), &obj); uerr != nil {
		t.Fatal(uerr)
	}
	if obj["learningEligibility"] != "candidate" || obj["learningReason"] != "structural_css" || obj["operationId"] != "op_1" || obj["html"] != "<tr>row</tr>" {
		t.Fatalf("unexpected JSON read: %s", stdout)
	}
	requireServed(t, done)

	url, done = fakeBridge(t, serveCommand("gethtml", 3, params, payload))
	stdout, _, err = runCLI(t, "--server", url, "--browser", "b-1", "--tab", "3", "gethtml", `tr[role="row"]`)
	if err != nil {
		t.Fatalf("human: %v", err)
	}
	want := "operationId: op_1\nlearningEligibility: candidate (structural_css) — can save as a new strategy with memory feedback\n"
	if !strings.HasSuffix(stdout, want) {
		t.Fatalf("stdout = %q, want suffix %q", stdout, want)
	}
	requireServed(t, done)
}
