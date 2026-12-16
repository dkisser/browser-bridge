// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The shared command manifest is the single owner of per-command facts. This
// test pins the Go-side classifications that live in core against it, so a
// landing or host-reporting rule added on one side cannot drift from the other.
func TestCommandManifestMatchesCoreClassifications(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "packages", "shared", "src", "commands.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest struct {
		Commands []struct {
			Name          string `json:"name"`
			Safety        string `json:"safety"`
			Executor      string `json:"executor"`
			Landing       bool   `json:"landing"`
			HostReporting bool   `json:"hostReporting"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if len(manifest.Commands) == 0 {
		t.Fatal("manifest has no commands")
	}
	seen := map[string]bool{}
	for _, c := range manifest.Commands {
		if c.Name == "" {
			t.Fatal("manifest entry without a name")
		}
		if seen[c.Name] {
			t.Fatalf("duplicate manifest entry %q", c.Name)
		}
		seen[c.Name] = true
		switch c.Safety {
		case "observer", "read", "write", "sensitive":
		default:
			t.Fatalf("%s: unknown safety level %q", c.Name, c.Safety)
		}
		switch c.Executor {
		case "dom", "service-worker":
		default:
			t.Fatalf("%s: unknown executor %q", c.Name, c.Executor)
		}
		if got := IsLandingCommand(c.Name); got != c.Landing {
			t.Errorf("%s: IsLandingCommand=%v, manifest says %v", c.Name, got, c.Landing)
		}
		if got := IsHostReportingCommand(c.Name); got != c.HostReporting {
			t.Errorf("%s: IsHostReportingCommand=%v, manifest says %v", c.Name, got, c.HostReporting)
		}
	}
	// Every command the Go side classifies as a landing/report must be in the
	// manifest too, not just the other direction.
	for _, name := range []string{"navigate", "goBack", "goForward", "refresh", "wait:navigation", "tab:new", "tab:switch", "pageinfo", "tab:list"} {
		if !seen[name] {
			t.Errorf("manifest is missing %q, which core classifies", name)
		}
	}
}
