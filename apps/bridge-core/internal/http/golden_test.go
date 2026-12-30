// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// goldenTool is one entry of the TS (FastMCP) tools/list export.
type goldenTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	// Annotations records the ADR-0074 advisory hints. The TS export had
	// none, so entries that declare nothing omit the key and keep their
	// bytes; the annotated tools carry it here.
	Annotations json.RawMessage `json:"annotations,omitempty"`
}

// updateGolden rewrites the fixture from the tools/list the Go server serves.
//
// The fixture is the contract, and on this branch the contract is what the Go
// server serves: the TS control plane it was exported from is deleted
// (ADR-0012, ADR-0044), so there is no second implementation to regenerate
// from. Regenerating here keeps the fixture a record of what is served rather
// than a file somebody edited by hand — and the comparison below still fails
// on any difference, which is the whole point of the fixture.
//
//	go test ./internal/http -run TestToolsListMatchesTheContract -update
var updateGolden = flag.Bool("update", false, "rewrite testdata/tools_list_ts.json from the served tools/list")

// TestToolsListMatchesTheContract diffs the Go server's tools/list against
// testdata/tools_list_ts.json — the contract, which was originally exported
// from the TS bridge-core's MCP server and has since been hand-edited to
// record one deliberate divergence. Read testdata/README.md before touching
// the fixture: regenerating it from the pre-rewrite worktree re-adds the two
// parameters the extension never implemented, which is precisely what three
// other files now pin as removed. The name deliberately stopped saying "TS"
// for that reason.
//
// Comparison is semantic: the served tool order differs by design (go-sdk
// sorts by name, FastMCP kept registration order; the MCP spec treats the
// list as a set), and JSON object key order inside schemas is normalized by
// unmarshalling both sides.
func TestToolsListMatchesTheContract(t *testing.T) {
	data, err := os.ReadFile("testdata/tools_list_ts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture []goldenTool
	if uerr := json.Unmarshal(data, &fixture); uerr != nil {
		t.Fatalf("parse fixture: %v", uerr)
	}
	if len(fixture) != 28 {
		t.Fatalf("fixture has %d tools, want 28", len(fixture))
	}

	srv := newTestServer(&fakeRouter{}, nil)
	session := newTestClient(t, srv)
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}

	served := make(map[string]*mcp.Tool, len(list.Tools))
	for _, tool := range list.Tools {
		if _, dup := served[tool.Name]; dup {
			t.Fatalf("duplicate tool name %q", tool.Name)
		}
		served[tool.Name] = tool
	}
	if len(served) != len(fixture) {
		t.Errorf("served %d tools, fixture has %d", len(served), len(fixture))
	}

	if *updateGolden {
		if err := writeGoldenFixture(served); err != nil {
			t.Fatalf("regenerate fixture: %v", err)
		}
		t.Logf("wrote %d tools to testdata/tools_list_ts.json", len(served))
		return
	}

	for _, want := range fixture {
		tool, ok := served[want.Name]
		if !ok {
			t.Errorf("tool %q missing from Go tools/list", want.Name)
			continue
		}
		if tool.Description != want.Description {
			t.Errorf("tool %q description mismatch:\n got: %q\nwant: %q", want.Name, tool.Description, want.Description)
		}
		// The client unmarshals InputSchema as generic JSON; re-marshal and
		// compare semantically against the fixture.
		gotSchema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Errorf("tool %q: marshal served schema: %v", want.Name, err)
			continue
		}
		var gotAny, wantAny any
		if err := json.Unmarshal(gotSchema, &gotAny); err != nil {
			t.Errorf("tool %q: re-parse served schema: %v", want.Name, err)
			continue
		}
		if err := json.Unmarshal(want.InputSchema, &wantAny); err != nil {
			t.Errorf("tool %q: parse fixture schema: %v", want.Name, err)
			continue
		}
		if !reflect.DeepEqual(gotAny, wantAny) {
			gotPretty, _ := json.MarshalIndent(gotAny, "", "  ")
			wantPretty, _ := json.MarshalIndent(wantAny, "", "  ")
			t.Errorf("tool %q inputSchema mismatch:\n got: %s\nwant: %s", want.Name, gotPretty, wantPretty)
		}

		var gotAnnAny, wantAnnAny any
		if tool.Annotations != nil {
			gotAnn, annErr := json.Marshal(tool.Annotations)
			if annErr != nil {
				t.Errorf("tool %q: marshal served annotations: %v", want.Name, annErr)
				continue
			}
			if annErr := json.Unmarshal(gotAnn, &gotAnnAny); annErr != nil {
				t.Errorf("tool %q: re-parse served annotations: %v", want.Name, annErr)
				continue
			}
		}
		if len(want.Annotations) > 0 {
			if err := json.Unmarshal(want.Annotations, &wantAnnAny); err != nil {
				t.Errorf("tool %q: parse fixture annotations: %v", want.Name, err)
				continue
			}
		}
		if !reflect.DeepEqual(gotAnnAny, wantAnnAny) {
			gotPretty, _ := json.Marshal(gotAnnAny)
			wantPretty, _ := json.Marshal(wantAnnAny)
			t.Errorf("tool %q annotations mismatch:\n got: %s\nwant: %s", want.Name, gotPretty, wantPretty)
		}
	}

	for name := range served {
		found := false
		for _, want := range fixture {
			if want.Name == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Go serves extra tool %q absent from the TS fixture", name)
		}
	}
}

// writeGoldenFixture rewrites the fixture from the served tools/list.
//
// The file keeps the order it already had — the fixture records a
// registration order the served list does not have, and reordering it would
// bury the actual change in noise — and every entry that is unchanged keeps
// its bytes, so a regeneration diff shows only what really moved.
func writeGoldenFixture(served map[string]*mcp.Tool) error {
	const path = "testdata/tools_list_ts.json"
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var existing []json.RawMessage
	if err := json.Unmarshal(data, &existing); err != nil {
		return err
	}
	old := make(map[string]json.RawMessage, len(existing))
	for _, raw := range existing {
		var entry goldenTool
		if err := json.Unmarshal(raw, &entry); err != nil {
			return err
		}
		old[entry.Name] = raw
	}

	var out bytes.Buffer
	out.WriteString("[\n")
	written := 0
	emit := func(name string) error {
		tool, ok := served[name]
		if !ok {
			return nil
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return err
		}
		entry := goldenTool{Name: tool.Name, Description: tool.Description, InputSchema: schema}
		if tool.Annotations != nil {
			annotations, annErr := json.Marshal(tool.Annotations)
			if annErr != nil {
				return annErr
			}
			entry.Annotations = annotations
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		// An entry that says the same thing keeps its bytes: the file is a
		// record, and a regeneration that reflows every line of it hides
		// the change it was run to record.
		if prev, ok := old[name]; ok && sameJSON(prev, raw) {
			raw = prev
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, raw, "  ", "  "); err != nil {
			return err
		}
		if written > 0 {
			out.WriteString(",\n")
		}
		out.WriteString("  ")
		out.Write(buf.Bytes())
		written++
		return nil
	}

	// The fixture's own order first.
	for _, raw := range existing {
		var entry goldenTool
		if err := json.Unmarshal(raw, &entry); err != nil {
			return err
		}
		if err := emit(entry.Name); err != nil {
			return err
		}
	}
	// Then anything the server serves that the fixture never recorded.
	names := make([]string, 0, len(served))
	for name := range served {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := old[name]; !ok {
			if err := emit(name); err != nil {
				return err
			}
		}
	}
	out.WriteString("\n]\n")
	return os.WriteFile(path, out.Bytes(), 0o644)
}

// sameJSON reports whether two JSON documents say the same thing, ignoring
// key order and whitespace.
func sameJSON(a, b []byte) bool {
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

// docs/mcp-setup.md carries a hand-maintained table of the same tools the
// golden fixture pins, and it drifted: `snapshot` was missing entirely and
// `list_browsers` listed no parameters. The fixture is the contract, so the
// doc being behind it means the first thing a new user reads disagrees with
// the first thing a client fetches — and nothing caught it, because the doc is
// prose.
//
// This pins the tool *names* only. Parameter-level parity would mean parsing a
// markdown table into schema shapes, and a test that elaborate would be a
// worse thing to maintain than the drift it prevents. A missing tool is the
// failure worth catching automatically; a mistyped parameter column is not.
func TestDocsListEveryToolTheFixturePins(t *testing.T) {
	data, err := os.ReadFile("testdata/tools_list_ts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture []goldenTool
	if uerr := json.Unmarshal(data, &fixture); uerr != nil {
		t.Fatalf("parse fixture: %v", uerr)
	}

	// From internal/http, the repo root is four levels up.
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "mcp-setup.md"))
	if err != nil {
		t.Fatalf("read docs/mcp-setup.md: %v", err)
	}
	for _, tool := range fixture {
		row := "| `" + tool.Name + "` |"
		if !strings.Contains(string(doc), row) {
			t.Errorf("docs/mcp-setup.md has no row for tool %q; the table has "+
				"drifted from the tools/list contract", tool.Name)
		}
	}
}
