// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

// Benchmarks for the control plane's half of the batch contract.
//
// What these numbers are: the router's own cost — validating a batch,
// recording it, encoding the frame, and turning the extension's answer back
// into the per-command results the agent reads. There is no browser here and
// the extension's answers are synthesized, so nothing browser-shaped is in
// the number.
//
// What these numbers are not: the end-to-end cost. The win of a batch is the
// agent inference it saves, and that moves with the model, the prompt and the
// concurrency; docs/batch-commands.md measures that end to end against a real
// browser. These benchmarks cover the part the control plane owns, which is
// the part worth watching in CI: a regression there shows up as a diff in a
// benchmark run, not as a slow afternoon.
//
// The comparison that matters is batch/N against single/N: the same N
// commands, carried by one envelope or by N of them. The difference is what
// the envelope itself costs — the route, the timer, the encode, the trace
// entry — and it is the part of the saving that does not depend on the model.
//
// Run them with:
//
//	go test -bench . -benchmem ./internal/core/
//
// The extension side of the batch has its own tests (apps/extension/tests/
// batch-command.test.ts); what is measured here is the Go half.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"testing"
	"time"
)

// benchSizes are the batch sizes worth measuring: one command (a batch that
// buys nothing), a handful, and the two ends of the allowed range.
var benchSizes = []int{1, 4, 8, 16, 20}

// benchBrowser is the extension's socket reduced to what the router asks of
// it: is it there, and did the frame go out.
//
// It discards the frames on purpose. A double that collected them would make
// the benchmark measure the collecting.
type benchBrowser struct{}

func (benchBrowser) HasExtension() bool { return true }

func (benchBrowser) SendToExtension(string) bool { return true }

// benchSender is the inbound client reduced to "a place to put the answer".
type benchSender struct{}

func (benchSender) Send(string) {}

// benchHook is a memory hook that does nothing.
//
// The trace path is real work, but a hook that appends to a slice would make
// the benchmark measure the slice, and the trace's own cost belongs to the
// store's benchmark rather than to the router's.
type benchHook struct{}

func (benchHook) RecordCommand(string, string, string, int, map[string]any)      {}
func (benchHook) RecordResult(string, string, string, int, ResponsePayload)      {}
func (benchHook) RecordRouterError(string, string, string, int, ResponsePayload) {}
func (benchHook) TakeSiteNote(string, string, int) string                        { return "" }

// newBenchRouter builds a router with an online browser and a scratch data
// directory, so a benchmark that writes a batch result file writes it into a
// directory that goes away with the benchmark.
func newBenchRouter(b *testing.B) (*Router, string) {
	b.Helper()
	b.Setenv("BB_HOME", b.TempDir())
	st, err := NewStateManager()
	if err != nil {
		b.Fatalf("NewStateManager: %v", err)
	}
	st.SetStatus(StatusOnline)
	r := NewRouter(
		st,
		benchBrowser{},
		&fakeRegistry{},
		log.New(io.Discard, "", 0),
		WithMemoryHook(benchHook{}),
	)
	return r, st.BrowserID()
}

// benchMembers builds n read-only members. Read-only because a benchmark
// should not depend on what the extension would do with a write.
func benchMembers(n int) []BatchCommand {
	members := make([]BatchCommand, n)
	for i := range members {
		members[i] = BatchCommand{
			Command: "gettext",
			TabID:   1,
			Params:  json.RawMessage(`{"selector":"body"}`),
		}
	}
	return members
}

// benchResults builds n member results the way the extension answers a batch.
func benchResults(n int) []BatchCommandResult {
	results := make([]BatchCommandResult, n)
	for i := range results {
		results[i] = BatchCommandResult{
			Index:   i,
			Command: "gettext",
			TabID:   1,
			State:   BatchStateOK,
			Data:    json.RawMessage(`{"text":"hello"}`),
		}
	}
	return results
}

// benchBatchEnvelope is the request: one envelope carrying n commands.
//
// It is built once and its id is rewritten per iteration, because the
// envelope's payload is the caller's work (the CLI and the MCP layer build
// it) and the router's cost is what this measures.
func benchBatchEnvelope(browserID string, n int) Envelope {
	payload, err := json.Marshal(CommandPayload{
		Command: BatchCommandName,
		Params: map[string]any{
			"budgetMs": 30000,
			"commands": benchMembers(n),
		},
	})
	if err != nil {
		panic(err)
	}
	return Envelope{
		Type:      TypeCommand,
		BrowserID: browserID,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}
}

// benchBatchResponse is the extension's answer: one ok result per member.
func benchBatchResponse(browserID string, n int) Envelope {
	results := make([]BatchCommandResult, n)
	for i := range results {
		results[i] = BatchCommandResult{
			Index:   i,
			Command: "gettext",
			TabID:   1,
			State:   BatchStateOK,
			Data:    json.RawMessage(`{"text":"hello"}`),
		}
	}
	data, err := json.Marshal(BatchResult{Results: results})
	if err != nil {
		panic(err)
	}
	payload, err := json.Marshal(ResponsePayload{Status: "ok", Data: data})
	if err != nil {
		panic(err)
	}
	return Envelope{
		Type:      TypeResponse,
		BrowserID: browserID,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}
}

// benchSingleEnvelope is the same one command, in its own envelope.
func benchSingleEnvelope(browserID string) Envelope {
	return Envelope{
		Type:      TypeCommand,
		BrowserID: browserID,
		Payload:   json.RawMessage(`{"command":"gettext","tabId":1,"params":{"selector":"body"}}`),
		Timestamp: time.Now().UnixMilli(),
	}
}

// benchSingleResponse is that command's answer.
func benchSingleResponse(browserID string) Envelope {
	payload, err := json.Marshal(ResponsePayload{
		Status: "ok",
		Data:   json.RawMessage(`{"text":"hello"}`),
	})
	if err != nil {
		panic(err)
	}
	return Envelope{
		Type:      TypeResponse,
		BrowserID: browserID,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}
}

// BenchmarkControlPlaneRoundTrip is the comparison worth watching: the same N
// commands, carried by one envelope or by N of them, through the whole
// control-plane path — validation, trace, encode, dispatch, and the response
// side that turns the answer back into per-command results.
//
// The two arms do the same work on the same commands; the difference between
// them is the envelope overhead the batch removes. Read the per-op cost of
// the batch arm against N times the per-op cost of the single arm.
func BenchmarkControlPlaneRoundTrip(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("batch/%d", n), func(b *testing.B) {
			r, browserID := newBenchRouter(b)
			sender := benchSender{}
			request := benchBatchEnvelope(browserID, n)
			answer := benchBatchResponse(browserID, n)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				id := fmt.Sprintf("bench-%d", i)
				request.ID = id
				answer.ID = id
				r.HandleInboundCommand(request, sender)
				r.HandleBrowserResponse(answer)
			}
		})

		b.Run(fmt.Sprintf("single/%d", n), func(b *testing.B) {
			r, browserID := newBenchRouter(b)
			sender := benchSender{}
			request := benchSingleEnvelope(browserID)
			answer := benchSingleResponse(browserID)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := 0; j < n; j++ {
					id := fmt.Sprintf("bench-%d-%d", i, j)
					request.ID = id
					answer.ID = id
					r.HandleInboundCommand(request, sender)
					r.HandleBrowserResponse(answer)
				}
			}
		})
	}
}

// BenchmarkBatchRejection measures the check that refuses a batch before
// anything is recorded or dispatched: over the limit, a forbidden command, a
// nested batch.
//
// It is cheap by design — a rejected batch must not cost anything — and this
// benchmark is what keeps it that way.
func BenchmarkBatchRejection(b *testing.B) {
	cases := []struct {
		name    string
		members []BatchCommand
	}{
		{
			name:    "over-limit",
			members: benchMembers(21),
		},
		{
			name:    "forbidden",
			members: []BatchCommand{{Command: "tab:new", TabID: 0}},
		},
		{
			name:    "nested",
			members: []BatchCommand{{Command: "batch", TabID: 0}},
		},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = BatchRejection(tc.members)
			}
		})
	}
}

// BenchmarkFinalizeBatch measures the response side alone: the extension's
// results in, the agent's payload out — counting the buckets, replacing an
// oversized result with a pointer to a file, and building the response.
//
// It is separate from the round trip because it is the half that grows with
// the size of the results, not with the number of envelopes.
func BenchmarkFinalizeBatch(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("members/%d", n), func(b *testing.B) {
			dir := b.TempDir()
			results := benchResults(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = FinalizeBatch(dir, fmt.Sprintf("bench-%d", i), results)
			}
		})
	}
}

// BenchmarkBatchStoredResult measures the path where a result is too large to
// return: the control plane writes it to a file and hands back a pointer.
//
// This one is disk-bound by design, and it is the price of the rule that a
// too-large result is a success rather than an error.
func BenchmarkBatchStoredResult(b *testing.B) {
	dir := b.TempDir()
	big := make([]byte, 150_000)
	for i := range big {
		big[i] = 'x'
	}
	results := []BatchCommandResult{{
		Index:   0,
		Command: "gethtml",
		TabID:   1,
		State:   BatchStateOK,
		Data:    json.RawMessage(`{"html":"` + string(big) + `"}`),
	}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = FinalizeBatch(dir, fmt.Sprintf("bench-%d", i), results)
	}
}

// BenchmarkFormatBatchResults measures the text the agent actually reads: a
// heading per command, that command's result under it, and the closing
// summary.
//
// It is pure text, so it is the most stable number in this file — and the
// one that grows with the size of what the agent has to read.
func BenchmarkFormatBatchResults(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("members/%d", n), func(b *testing.B) {
			data := BatchResponseData{Results: benchResults(n)}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = FormatBatchResults(data)
			}
		})
	}
}

// BenchmarkBatchResponseJSON measures the JSON each response path pays for the
// same n commands, and the part of it that belongs to the batch.
//
// A single command's answer is parsed once — the trace needs its host and its
// status — and then handed on as the bytes the extension sent: the router
// wraps them in an envelope and never writes the command's own data back. A
// batch's answer has to be read as structure (the control plane needs every
// member's state to count the buckets and to decide which result is too large
// to return) and then written back out again.
//
// The two arms below are the whole response side of each path, envelope encode
// included, so the difference between them is the response-side cost of the
// batch shape rather than a comparison of unlike pieces. The decode and encode
// arms split the batch's own work into the two halves it is made of.
//
// It is the answer to "why is a batch more expensive on the control plane than
// the same commands sent one at a time", and the counting is not the answer:
// BenchmarkFinalizeBatch shows the counting costs about 0.6 us at twenty
// members, while the JSON around it costs several times that.
func BenchmarkBatchResponseJSON(b *testing.B) {
	for _, n := range benchSizes {
		// The single path's response side, for the same n commands: each
		// answer is parsed for the trace and then wrapped in an envelope.
		b.Run(fmt.Sprintf("single/members/%d", n), func(b *testing.B) {
			envelope := benchSingleResponse("bench-browser")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := 0; j < n; j++ {
					var payload ResponsePayload
					if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
						b.Fatalf("decode response payload: %v", err)
					}
					if _, err := json.Marshal(Envelope{
						Type:      TypeResponse,
						BrowserID: envelope.BrowserID,
						Payload:   envelope.Payload,
						Timestamp: envelope.Timestamp,
					}); err != nil {
						b.Fatalf("encode envelope: %v", err)
					}
				}
			}
		})

		// The batch path's response side: the same work, once, plus reading
		// the members as structure and writing them back out.
		b.Run(fmt.Sprintf("batch/members/%d", n), func(b *testing.B) {
			envelope := benchBatchResponse("bench-browser", n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var payload ResponsePayload
				if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
					b.Fatalf("decode response payload: %v", err)
				}
				var result BatchResult
				if err := json.Unmarshal(payload.Data, &result); err != nil {
					b.Fatalf("decode batch result: %v", err)
				}
				raw, err := json.Marshal(BatchResponseData{Results: result.Results})
				if err != nil {
					b.Fatalf("encode batch response data: %v", err)
				}
				out := ResponsePayload{Status: "ok", Data: raw}
				encoded, err := json.Marshal(out)
				if err != nil {
					b.Fatalf("encode response payload: %v", err)
				}
				if _, err := json.Marshal(Envelope{
					Type:      TypeResponse,
					BrowserID: envelope.BrowserID,
					Payload:   encoded,
					Timestamp: envelope.Timestamp,
				}); err != nil {
					b.Fatalf("encode envelope: %v", err)
				}
			}
		})

		b.Run(fmt.Sprintf("decode/members/%d", n), func(b *testing.B) {
			envelope := benchBatchResponse("bench-browser", n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var payload ResponsePayload
				if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
					b.Fatalf("decode response payload: %v", err)
				}
				var result BatchResult
				if err := json.Unmarshal(payload.Data, &result); err != nil {
					b.Fatalf("decode batch result: %v", err)
				}
			}
		})

		b.Run(fmt.Sprintf("encode/members/%d", n), func(b *testing.B) {
			data := BatchResponseData{Results: benchResults(n)}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				raw, err := json.Marshal(data)
				if err != nil {
					b.Fatalf("encode batch response data: %v", err)
				}
				out := ResponsePayload{Status: "ok", Data: raw}
				if _, err := json.Marshal(out); err != nil {
					b.Fatalf("encode response payload: %v", err)
				}
			}
		})
	}
}
