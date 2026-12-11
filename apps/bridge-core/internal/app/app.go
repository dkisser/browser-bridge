// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// Package app assembles the bridge-core control plane from its parts,
// mirroring the wiring in src/index.ts. The hidden `bridge serve` subcommand
// parses the BRIDGE_* environment into a Config (ConfigFromEnv); the e2e
// spike test drives Run directly.
//
// About the bare `src/...` paths in the port-lineage comments throughout this
// tree: they are the deleted TypeScript control plane, which lived at
// apps/bridge-core/src/ (and, for the CLI half, apps/cli/src/) before ADR-0012
// replaced it with this module. Nothing resolves those paths on this branch —
// grep finds nothing, which is the part that wastes a reader's time. The TS
// source is still in the `main` worktree, so `git worktree add ../main-ref
// main` is the next step when a comment points at a `src/` file and you need
// to know what it did.
package app

import (
	"context"
	"log"
	"time"

	"browser-bridge/internal/core"
	"browser-bridge/internal/http"
	"browser-bridge/internal/memory"
	"browser-bridge/internal/ws"
)

// Default ports: WEBSOCKET_PORT / LOCAL_WS_PORT in packages/shared/src/
// constants.ts, plus the MCP default from src/index.ts.
const (
	DefaultInboundPort = 3001
	DefaultBrowserPort = 3002
	DefaultMCPPort     = 3003
	DefaultMCPTimeout  = 10 * time.Second
	DefaultInboundHost = "127.0.0.1"
	DefaultBrowserHost = "127.0.0.1"
	DefaultMCPHost     = "127.0.0.1"
)

type Config struct {
	InboundPort     int
	InboundHostname string
	BrowserPort     int
	BrowserHostname string
	MCPPort         int
	MCPHostname     string
	MCPTimeout      time.Duration
	APIKeys         []string
	Version         string
	// BufferTimeout overrides the 5s command buffer (0 keeps the default).
	// Exists for the e2e spike test.
	BufferTimeout time.Duration
	Logger        *log.Logger
}

func (c *Config) setDefaults() {
	if c.InboundPort == 0 {
		c.InboundPort = DefaultInboundPort
	}
	if c.InboundHostname == "" {
		c.InboundHostname = DefaultInboundHost
	}
	if c.BrowserPort == 0 {
		c.BrowserPort = DefaultBrowserPort
	}
	if c.BrowserHostname == "" {
		c.BrowserHostname = DefaultBrowserHost
	}
	if c.MCPPort == 0 {
		c.MCPPort = DefaultMCPPort
	}
	if c.MCPHostname == "" {
		c.MCPHostname = DefaultMCPHost
	}
	if c.MCPTimeout == 0 {
		c.MCPTimeout = DefaultMCPTimeout
	}
	if c.Logger == nil {
		c.Logger = log.Default()
	}
}

// Run assembles the control plane and blocks until ctx is canceled, then
// shuts the servers down.
func Run(ctx context.Context, cfg Config) error {
	cfg.setDefaults()
	logger := cfg.Logger

	stateOpts := []core.StateOption{}
	if cfg.BufferTimeout != 0 {
		stateOpts = append(stateOpts, core.WithBufferTimeout(cfg.BufferTimeout))
	}
	st, err := core.NewStateManager(stateOpts...)
	if err != nil {
		return err
	}
	logger.Printf("Browser ID: %s", st.BrowserID())

	reg := core.NewRegistry()

	pm := core.NewPairingManager(st.ExtensionTokenHash, st.SetExtensionTokenHash)

	// BrowserServer needs a Router reference; the getter resolves it after
	// the Router is constructed (index.ts uses the same closure trick).
	var rt *core.Router
	browser := ws.NewBrowser(ws.BrowserOptions{
		Port:      cfg.BrowserPort,
		Hostname:  cfg.BrowserHostname,
		GetRouter: func() ws.BrowserRouter { return rt },
		Pairing:   pm,
		Logger:    logger,
	})

	// The self-learning store (ADRs 0018-0022). It lives beside the pairing
	// config under $BB_HOME/data and is given the router, not the adapters, so
	// a Trace covers CLI traffic as well as MCP traffic. A failure here is
	// logged and the control plane comes up without it: a learning system that
	// can stop the browser from being driven is worse than no learning.
	mem, memErr := memory.New(memory.Options{
		DataDir:    st.DataDir(),
		BrowserID:  st.BrowserID(),
		Compressor: memory.NewCompressorFromEnv(),
		Logf:       logger.Printf,
		// This is the process that owns $BB_HOME/data. A CLI or bench that
		// opens a second Manager over it must not rotate: doing so renames the
		// live stream out from under this one's open handle and stops its
		// learning for the rest of its life, silently.
		OwnsRotation: true,
	})
	if memErr != nil {
		logger.Printf("self-learning disabled: %v", memErr)
	}

	routerOpts := []core.RouterOption{}
	if mem != nil {
		routerOpts = append(routerOpts, core.WithMemoryHook(mem))
	}
	rt = core.NewRouter(st, browser, reg, logger, routerOpts...)

	in := ws.NewInbound(ws.InboundOptions{
		Port:     cfg.InboundPort,
		Hostname: cfg.InboundHostname,
		Auth:     authorizer(cfg.APIKeys),
		Router:   rt,
		Registry: reg,
		Logger:   logger,
	})

	mcpSrv := http.NewMCP(http.MCPOptions{
		Port:           cfg.MCPPort,
		Hostname:       cfg.MCPHostname,
		Router:         rt,
		Registry:       reg,
		DefaultTimeout: cfg.MCPTimeout,
		Version:        cfg.Version,
		Logger:         logger,
		Memory:         memoryHook(mem),
		Memories:       memoryReader(mem, st.DataDir()),
		DataDir:        st.DataDir(),
	})

	// Start order matches index.ts: browser, inbound, MCP.
	//
	// A failure part-way through has to unwind what already started. The
	// servers before the failing one are bound and accepting, and a caller
	// that handles this error instead of exiting is left with listeners it
	// has no handle to — `bridge serve` surfaces the failure and the process
	// can outlive it. Each Shutdown is a no-op for a server that never
	// started, so the unwind can be written once for all three.
	shutdownOne := func(name string, fn func(context.Context) error) {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		if err := fn(sctx); err != nil {
			logger.Printf("%s shutdown: %v", name, err)
		}
	}
	if err := browser.Start(ctx); err != nil {
		return err
	}
	if err := in.Start(ctx); err != nil {
		shutdownOne("browser", browser.Shutdown)
		return err
	}
	if err := mcpSrv.Start(ctx); err != nil {
		shutdownOne("inbound", in.Shutdown)
		shutdownOne("browser", browser.Shutdown)
		return err
	}

	logger.Printf("bridge-core ready: inbound=%d, browser=%d, mcp=%d", cfg.InboundPort, cfg.BrowserPort, cfg.MCPPort)

	// The background learner. Started last so it never competes with the
	// three servers coming up, and stopped by the same ctx that shuts them
	// down (ADR-0020).
	if mem != nil {
		mem.Start(ctx)
		defer func() {
			if err := mem.Close(); err != nil {
				logger.Printf("memory close: %v", err)
			}
		}()
	}

	<-ctx.Done()

	// Each server gets its own 5s budget. A single shared context gets
	// carved up between the three Shutdown calls and the second / third
	// one can land on a budget that's already nearly spent; if
	// inbound.Shutdown burns 4s on tracked keep-alive closes, browser and
	// MCP shutdown race the deadline. The browserserver and mcpserver each
	// do their own http.Server.Shutdown, which already takes a 5s timeout,
	// so the budget is the natural one for each.
	shutdownOne("inbound", in.Shutdown)
	shutdownOne("browser", browser.Shutdown)
	// Wait for the MCP server's watcher goroutine to finish closing the
	// underlying http.Server. Returning before that race leaves the listener
	// and tracked connections to the process exit.
	shutdownOne("mcp", mcpSrv.Shutdown)
	return nil
}

// memoryHook adapts the concrete store to the interface the router and the MCP
// server hold. A nil *memory.Manager becomes a nil interface here on purpose —
// a typed nil in an interface would pass the != nil checks and panic on use.
func memoryHook(m *memory.Manager) core.MemoryHook {
	if m == nil {
		return nil
	}
	return m
}

// memoryReader adapts the same Manager to the read half the memory tools call
// (ADR-0039). One manager, two faces, for the reason core.MemoryHook keeps no
// read methods: the router needs a hook it can call on every command's two
// paths, while memory_show is an explicit pull the agent asked for.
//
// The guide functions are package-level over a data directory rather than
// Manager methods, so the directory is passed in — it is the same st.DataDir()
// memory.New was given, and *not* Store.Dir(), which is the cards subdirectory
// and would put guides under data/cards/guides. A nil *memory.Manager becomes a
// nil interface here on purpose, as above: a typed nil would pass the != nil
// checks and panic on use.
func memoryReader(m *memory.Manager, dataDir string) http.MemoryReader {
	if m == nil {
		return nil
	}
	return &managerReader{m: m, dir: dataDir}
}

// managerReader is the adapter. It holds no state beyond what it already has,
// so it is safe for the concurrent calls the MCP server makes.
type managerReader struct {
	m   *memory.Manager
	dir string
}

func (r *managerReader) ListHosts() []string { return r.m.Store().Hosts() }

func (r *managerReader) ReadCard(host string) (*memory.SiteCard, error) {
	return r.m.Store().Read(host)
}

func (r *managerReader) ReadGuide(host string) (string, error) {
	return memory.ReadGuide(r.dir, host)
}

func (r *managerReader) GuidePath(host string) string {
	return memory.GuidePath(r.dir, host)
}

func (r *managerReader) LastPageDigest(host string) (*memory.PageDigest, int64, error) {
	return r.m.LastPageDigest(host)
}

// authorizer picks the auth provider the way index.ts does: no BRIDGE_API_KEYS
// → NoopAuthProvider, else ApiKeyAuthProvider over the trimmed key list.
func authorizer(apiKeys []string) ws.Authorizer {
	if len(apiKeys) == 0 {
		return ws.NoopAuthorizer{}
	}
	return ws.NewAPIKeyAuthorizer(apiKeys)
}
