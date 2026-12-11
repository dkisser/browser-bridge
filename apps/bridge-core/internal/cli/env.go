// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

// The service lifecycle implementation (env.go, commands.go, service.go,
// supervise.go, logs.go, plist.go, runner.go) is the Go port of
// install/bridge.sh.tmpl. Semantics, messages, and exit codes follow the
// bash implementation; the macOS supervisor design is documented in
// docs/adr/0005 (launchd KeepAlive + foreground supervisor).

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"browser-bridge/internal/app"

	"browser-bridge/internal/core"
)

// Default ports: packages/shared/src/constants.ts (WEBSOCKET_PORT,
// LOCAL_WS_PORT, MCP Streamable HTTP).
const (
	defaultWSPort    = 3001
	defaultLocalPort = 3002
	defaultMCPPort   = 3003

	// LaunchAgentLabel is the launchd job label (unchanged from the bash
	// implementation so existing installs are recognized).
	LaunchAgentLabel = "com.browser-bridge.bridge"

	// serviceName is the *service's* display and file-stem name: log file,
	// pidfile, and the bash-parity status/lifecycle messages. The daemon
	// process itself is now `bridge serve` (ADR-0013) — a subcommand of the
	// bridge binary — but the service keeps the bridge-core name so existing
	// installs keep their logs, pidfiles, and user-facing text.
	serviceName = "bridge-core"
)

// Env carries the service-management configuration resolved from the process
// environment. Tests construct it directly; GOOS and the poll timings are
// fields so darwin-only behavior and slow timeouts are exercisable anywhere.
type Env struct {
	BBHome       string // $BB_HOME, default ~/.browser-bridge
	ExtensionDir string // $BB_EXTENSION_DIR, default ~/Browser-Bridge
	HomeDir      string
	GOOS         string // defaults to runtime.GOOS

	WSPort    int
	LocalPort int
	MCPPort   int
	WSHost    string
	LocalHost string
	MCPHost   string

	APIKeys string // BRIDGE_API_KEYS, passed through to the daemon

	// UpdateOrg/UpdateRepo build the install.sh URL for `service update`
	// (ORG/REPO env; the host:port form switches to plain http for mocks).
	UpdateOrg  string
	UpdateRepo string

	// Poll timing for process liveness and port-bind waits. Defaults match
	// the bash implementation (100ms ticks, 5s bind budget, 3s SIGTERM
	// grace); tests shrink them.
	pollInterval     time.Duration
	bindWaitAttempts int
	termWaitAttempts int
}

// EnvFromOSEnv resolves the environment exactly like the bash script header.
func EnvFromOSEnv() (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	e := &Env{
		BBHome:       orEnv("BB_HOME", filepath.Join(home, ".browser-bridge")),
		ExtensionDir: orEnv("BB_EXTENSION_DIR", filepath.Join(home, "Browser-Bridge")),
		HomeDir:      home,
		GOOS:         resolveGOOS(),
		// The app package's constants, not a second copy of the literal. These
		// three used to be spelled out here, and the effect was that
		// app.DefaultInboundHost / DefaultBrowserHost / DefaultMCPHost read as
		// the authority while being dead in the path that actually runs:
		// childEnv always exports BRIDGE_*_HOSTNAME, so the daemon never sees
		// an empty hostname and setDefaults never reaches these fields. Change
		// a constant and the supervisor would still hand the old host to the
		// daemon, with nothing to notice.
		WSHost:           orEnv("BRIDGE_WS_HOSTNAME", app.DefaultInboundHost),
		LocalHost:        orEnv("BRIDGE_LOCAL_HOSTNAME", app.DefaultBrowserHost),
		MCPHost:          orEnv("BRIDGE_MCP_HOSTNAME", app.DefaultMCPHost),
		APIKeys:          os.Getenv("BRIDGE_API_KEYS"),
		UpdateOrg:        orEnv("ORG", "dkisser"),
		UpdateRepo:       orEnv("REPO", "browser-bridge"),
		pollInterval:     100 * time.Millisecond,
		bindWaitAttempts: 50,
		termWaitAttempts: 30,
	}
	for _, p := range []struct {
		name string
		dst  *int
		def  int
	}{
		{"BRIDGE_WS_PORT", &e.WSPort, defaultWSPort},
		{"BRIDGE_LOCAL_PORT", &e.LocalPort, defaultLocalPort},
		{"BRIDGE_MCP_PORT", &e.MCPPort, defaultMCPPort},
	} {
		raw := os.Getenv(p.name)
		if raw == "" {
			*p.dst = p.def
			continue
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid %s %q: %w", p.name, raw, err)
		}
		*p.dst = v
	}
	return e, nil
}

func orEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// resolveGOOS picks the platform the bridge service layer should treat the
// host as. Defaults to runtime.GOOS (the compiled platform); the BB_GOOS
// env override is read so install.sh's macOS BATS suite can run on a
// Linux CI runner without rebuilding for darwin. The override is gated on
// BB_TESTING=1 so production binaries never accept a spoofed value.
func resolveGOOS() string {
	if os.Getenv("BB_TESTING") == "1" {
		if v := os.Getenv("BB_GOOS"); v == "darwin" || v == "linux" {
			return v
		}
	}
	return runtime.GOOS
}

// ---- Well-known paths (all under BBHome except the login LaunchAgent) ----

// BridgeBin is the single installed binary: the CLI, the supervisor
// (`bridge service up --foreground`), and the daemon (`bridge serve`) all
// run from it (ADR-0013).
func (e *Env) BridgeBin() string { return filepath.Join(e.BBHome, "bin", "bridge") }

// LogDir holds bridge-core.log and launchagent.log.
func (e *Env) LogDir() string { return filepath.Join(e.BBHome, "logs") }

// RunDir holds the pidfiles.
func (e *Env) RunDir() string { return filepath.Join(e.BBHome, "run") }

// DataDir holds persistent data that must survive upgrades and uninstalls
// (ADR-0017): config.json (pairing state) today, the audit trail and agent
// memory later. install.sh never writes here and Uninstall keeps it unless
// --purge is given. The name comes from core so the CLI can never disagree
// with the StateManager about what to preserve.
func (e *Env) DataDir() string { return filepath.Join(e.BBHome, core.DataDirName) }

// LogFile is the daemon's stdout/stderr log.
func (e *Env) LogFile() string { return filepath.Join(e.LogDir(), serviceName+".log") }

// PidFile records the daemon pid.
func (e *Env) PidFile() string { return filepath.Join(e.RunDir(), serviceName+".pid") }

// SupervisorPidFile records the foreground supervisor pid.
func (e *Env) SupervisorPidFile() string { return filepath.Join(e.RunDir(), "supervisor.pid") }

// LaunchAgentPlist is the login auto-start plist (macOS).
func (e *Env) LaunchAgentPlist() string {
	return filepath.Join(e.HomeDir, "Library", "LaunchAgents", LaunchAgentLabel+".plist")
}

// StagingPlist is the plist `service up` bootstraps from when login
// auto-start is disabled.
func (e *Env) StagingPlist() string {
	return filepath.Join(e.BBHome, "launchagents", LaunchAgentLabel+".plist")
}

// Enabled reports whether login auto-start is on (plist present in
// ~/Library/LaunchAgents).
func (e *Env) Enabled() bool {
	_, err := os.Stat(e.LaunchAgentPlist())
	return err == nil
}

// childEnv is the environment the daemon (`bridge serve`) is spawned with:
// the inherited environment plus the resolved BB_HOME/ports/hostnames, so
// StateManager picks the same prefix install.sh used.
func (e *Env) childEnv() []string {
	return append(os.Environ(),
		"BB_HOME="+e.BBHome,
		"BRIDGE_WS_PORT="+strconv.Itoa(e.WSPort),
		"BRIDGE_WS_HOSTNAME="+e.WSHost,
		"BRIDGE_LOCAL_PORT="+strconv.Itoa(e.LocalPort),
		"BRIDGE_LOCAL_HOSTNAME="+e.LocalHost,
		"BRIDGE_MCP_PORT="+strconv.Itoa(e.MCPPort),
		"BRIDGE_MCP_HOSTNAME="+e.MCPHost,
		"BRIDGE_API_KEYS="+e.APIKeys,
	)
}
