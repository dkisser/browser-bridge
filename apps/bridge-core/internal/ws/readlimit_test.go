// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package ws

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"browser-bridge/internal/core"
)

// The read limit is the difference between "the answer is large" and "the
// connection is gone".
//
// coder/websocket defaults to 32768 bytes per message and closes the
// connection when a frame exceeds it. Every result this bridge carries can
// be larger than that — a page's HTML, a screenshot's data URL, a batch
// member's result — and the symptom of hitting the limit is a command that
// times out with nothing in the log to explain it. The failure looks like
// the browser being slow.
//
// These tests pin the limit from both ends: the client reads a large answer,
// and the server reads a large command.

// largePayload is comfortably past the library's 32 KiB default and past
// the 100K-character presentation limit it has to carry.
const largePayload = 300_000

func TestClientReadsALargeResponse(t *testing.T) {
	url, done := fakeServer(t, func(conn *websocket.Conn) error {
		env, err := readEnvelope(conn)
		if err != nil {
			return err
		}
		return writeResponse(conn, env.ID, `{"status":"ok","data":{"html":"`+strings.Repeat("x", largePayload)+`"}}`)
	})

	client := dial(t, url)
	env, err := client.SendCommand(context.Background(), "b-1", core.CommandPayload{
		Command: "gethtml",
		TabID:   1,
		Params:  map[string]any{"selector": "body"},
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("SendCommand: %v", err)
	}
	if !strings.Contains(string(env.Payload), strings.Repeat("x", 100)) {
		t.Errorf("the large payload did not arrive intact: %d bytes", len(env.Payload))
	}
	requireServed(t, done)
}

// The server side carries the same limit: the daemon reads the extension's
// answers, and an answer bigger than 32 KiB used to kill the connection
// before the batch's presentation limit could ever apply.
func TestServerReadsALargeCommand(t *testing.T) {
	url, done := fakeServer(t, func(conn *websocket.Conn) error {
		conn.SetReadLimit(MaxMessageBytes)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if len(data) < largePayload {
			return fmt.Errorf("the large frame arrived short: %d bytes", len(data))
		}
		return nil
	})

	client := dial(t, url)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw := `{"command":"gethtml","tabId":1,"params":{"selector":"` + strings.Repeat("y", largePayload) + `"}}`
	if err := client.conn.Write(ctx, websocket.MessageText, []byte(raw)); err != nil {
		t.Fatalf("write: %v", err)
	}
	requireServed(t, done)
}
