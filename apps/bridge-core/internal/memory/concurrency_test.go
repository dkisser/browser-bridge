// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"browser-bridge/internal/core"
)

// The router records from every command goroutine at once, so the live state
// is shared mutable state touched by all of them. These tests exist to run
// under -race: driving the manager sequentially (as the behavioural tests do)
// cannot see a race at all.
func TestConcurrentRecordingIsRaceFree(t *testing.T) {
	m := newTestManager(t, "b-1")
	seedCard(t, m, "news.example.com")

	const tabs = 8
	const perTab = 25
	var wg sync.WaitGroup
	for tab := 0; tab < tabs; tab++ {
		wg.Add(1)
		go func(tab int) {
			defer wg.Done()
			host := fmt.Sprintf("host-%d.example.com", tab)
			for i := 0; i < perTab; i++ {
				env := fmt.Sprintf("t%d-c%d", tab, i)
				m.RecordCommand(env, "navigate", host, tab, map[string]any{"url": "https://" + host + "/"})
				m.RecordResult(env, "navigate", host, tab, core.ResponsePayload{
					Status: "ok",
					Data:   json.RawMessage(`{"url":"https://` + host + `/","title":"T"}`),
				})
				sEnv := fmt.Sprintf("t%d-s%d", tab, i)
				m.RecordCommand(sEnv, "snapshot", host, tab, nil)
				m.RecordResult(sEnv, "snapshot", host, tab, okPayload(snapshotJSON(testSnapshot)))
				// The read side of the same state: the landing pointer, the
				// pull and the learning path all touch the manager at once.
				_ = m.LandingPointer("navigate", host, tab)
				_, _ = m.Pull(host, "https://"+host+"/")
				info := m.FinishRead(
					core.CommandPayload{Command: "gettext", TabID: tab, Params: map[string]any{"selector": "tr.zA"}},
					core.Observation{URL: "https://" + host + "/", Document: "d1", View: "v1", Landmarks: "10001", Matched: true},
					core.ResponsePayload{Status: "ok"})
				if info != nil {
					_, _ = m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
						"operationId": info.OperationID, "outcome": "success", "purpose": "Read the first entry"}})
				}
			}
		}(tab)
	}
	wg.Wait()
}

// The landing pointer and the recording of a landing racing on the same tab
// is the exact shape of "the agent asked for its pointer while the next
// command was landing".
func TestTheLandingPointerRacesWithRecording(t *testing.T) {
	m := newTestManager(t, "b-1")
	seedCard(t, m, "news.example.com")

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		env := fmt.Sprintf("e%d", i)
		wg.Add(2)
		go func() {
			defer wg.Done()
			m.RecordCommand(env, "navigate", "news.example.com", 1, map[string]any{"url": "https://news.example.com/"})
			m.RecordResult(env, "navigate", "news.example.com", 1, core.ResponsePayload{
				Status: "ok",
				Data:   json.RawMessage(`{"url":"https://news.example.com/"}`),
			})
		}()
		go func() {
			defer wg.Done()
			_ = m.LandingPointer("navigate", "news.example.com", 1)
		}()
	}
	wg.Wait()
}

// Learning runs while the router keeps writing, which is the arrangement the
// daemon actually has: a feedback writes a card while commands are being
// recorded.
func TestLearningRunsWhileRecordingContinues(t *testing.T) {
	m := newTestManager(t, "b-1")
	seedCard(t, m, "news.example.com")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 30; i++ {
			env := fmt.Sprintf("e%d", i)
			m.RecordCommand(env, "navigate", "news.example.com", i%3, map[string]any{"url": "https://news.example.com/"})
			m.RecordResult(env, "navigate", "news.example.com", i%3, core.ResponsePayload{
				Status: "ok", Data: json.RawMessage(`{"url":"https://news.example.com/"}`),
			})
		}
	}()
	for i := 0; i < 10; i++ {
		info := m.FinishRead(
			core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": "tr.zA"}},
			core.Observation{URL: "https://news.example.com/", Document: "d1", View: "v1", Landmarks: "10001", Matched: true},
			core.ResponsePayload{Status: "ok"})
		if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
			"operationId": info.OperationID, "outcome": "success", "purpose": "Read the first entry"}}); err != nil {
			t.Fatalf("feedback: %v", err)
		}
	}
	<-done
}

// Three router paths drop a command without ever producing a result: the send
// to the extension fails, the MCP sendCommand timeout calls RemoveRoute, and
// the client disconnects. Each one strands an inflight entry for as long as
// the daemon lives, and the timeout path makes it routine rather than exotic.
func TestInflightIsBoundedWhenResultsNeverLand(t *testing.T) {
	m := newTestManager(t, "b-leak")
	for i := 0; i < maxInflight*2; i++ {
		m.RecordCommand(envID(i), "gettext", "news.example.com", 1, map[string]any{"selector": "@e1"})
	}
	m.mu.Lock()
	n := len(m.inflight)
	m.mu.Unlock()
	if n > maxInflight {
		t.Fatalf("inflight grew to %d entries, want at most %d", n, maxInflight)
	}
	// And a live command still resolves: the eviction drops the oldest, not the
	// one that was just recorded.
	last := envID(maxInflight*2 - 1)
	m.mu.Lock()
	_, present := m.inflight[last]
	m.mu.Unlock()
	if !present {
		t.Error("the most recent command was evicted rather than the oldest")
	}
	first := envID(0)
	m.mu.Lock()
	_, stale := m.inflight[first]
	m.mu.Unlock()
	if stale {
		t.Error("the oldest command was kept; the order is not insertion order")
	}
}

func envID(i int) string {
	return "e" + strconv.Itoa(i)
}
