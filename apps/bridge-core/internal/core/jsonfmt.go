// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"bytes"
	"encoding/json"
)

// The two formatting rules the wire and the presentation share.
//
// They live here because three callers need the same answers: the batch
// renderer in this package, the MCP layer's single-read guards, and the
// CLI's batch rendering. A second copy of "how long is this string" or
// "how is this JSON indented" is how the surfaces start disagreeing about
// the same payload — which is why the MCP layer calls these instead of
// keeping its own.

// UTF16Length counts UTF-16 code units, matching the JavaScript
// string.length the TS read guards compare against MAX_READ_RESULT_CHARS.
//
// The limit is a limit on what an agent's context window can hold, and that
// window counts UTF-16 code units — not bytes, not runes. A page of emoji
// is twice as long in code units as it is in characters, and measuring it
// wrong would let it through.
func UTF16Length(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// IndentJSON renders data like JSON.stringify(data, null, 2): two-space
// indent, key order and string bytes preserved (json.Indent copies both
// verbatim). A missing or null value becomes emptyDefault, matching
// `result.data ?? <default>` in the TS tools.
func IndentJSON(data json.RawMessage, emptyDefault string) (string, error) {
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		data = json.RawMessage(emptyDefault)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return "", err
	}
	return out.String(), nil
}
