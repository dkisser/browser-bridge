// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
//
// bench-batch: what does one batch actually buy?
//
// The batch tool's claim is not "the bridge got faster" — the bridge was
// never the bottleneck. The claim is that the AGENT makes fewer round trips:
// one envelope instead of N, so N-1 LLM inferences disappear.
//
// So this measures the two halves separately:
//
//   one-by-one : N envelopes on one connection, each one a full round trip
//   batch      : 1 envelope carrying the same N commands
//
// and reports the bridge-side wall clock for each, so the saving that is
// left after the round trips collapse can be stated as a number instead of a
// feeling. The agent-side saving is (N-1) LLM inferences — the script cannot
// measure that, because the model is not on this side of the wire, so it is
// reported as a count and the reader multiplies it by their own inference
// cost.
//
// One connection is used for both modes, because that is how an agent talks
// to the bridge (MCP keeps one streamable-HTTP session). A per-command
// connection would measure the TLS/WS handshake too, which is the caller's
// choice, not the bridge's.

interface CommandSpec {
  command: string;
  tabId?: number;
  params?: Record<string, unknown>;
}

interface Envelope {
  id: string;
  type: 'command' | 'response';
  browserId: string;
  payload?: unknown;
  timestamp: number;
  timeoutMs?: number;
}

interface Options {
  server: string;
  browser: string;
  tab: number;
  count: number;
  repeat: number;
  timeoutMs: number;
  json: boolean;
}

const USAGE = `bench-batch — compare N separate commands against one batch

Usage:
  bun scripts/bench-batch.ts --browser <id> [--tab <id>] [options]

Options:
  --browser <id>   Browser Bridge id (bridge browser:list)
  --tab <id>       Tab to run the read commands on (default: the active tab)
  --count <n>      How many commands per round (default 4)
  --server <url>   Inbound WebSocket (default ws://127.0.0.1:3001)
  --repeat <n>     Rounds to run, report the median (default 3)
  --timeout <ms>   Per-request deadline (default 30000)
  --json           Machine-readable output
  --help           This text

The command set is fixed and read-only: pageinfo, gettext(body),
gethtml(body), snapshot. It is the "read the page and act on it" shape that a
real task produces, and it costs the page nothing to run it again.
`;

function parseArgs(argv: string[]): Options {
  const opts: Options = {
    server: 'ws://127.0.0.1:3001',
    browser: '',
    tab: 0,
    count: 4,
    repeat: 3,
    timeoutMs: 30000,
    json: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const next = (): string => {
      const value = argv[++i];
      if (value === undefined) throw new Error(`${arg} needs a value`);
      return value;
    };
    switch (arg) {
      case '--browser':
        opts.browser = next();
        break;
      case '--tab':
        opts.tab = Number(next());
        break;
      case '--server':
        opts.server = next();
        break;
      case '--count':
        opts.count = Math.max(1, Number(next()));
        break;
      case '--repeat':
        opts.repeat = Math.max(1, Number(next()));
        break;
      case '--timeout':
        opts.timeoutMs = Number(next());
        break;
      case '--json':
        opts.json = true;
        break;
      case '--help':
      case '-h':
        process.stdout.write(USAGE);
        process.exit(0);
        break;
      default:
        throw new Error(`unknown argument: ${arg}`);
    }
  }
  if (!opts.browser) throw new Error('--browser <id> is required');
  return opts;
}

// The read-only command set. Every one of them is a thing an agent does
// before it decides anything, so the sequence is representative without
// touching the page's state.
function scenario(tabId: number, count: number): CommandSpec[] {
  const kinds: CommandSpec[] = [
    { command: 'pageinfo', tabId },
    { command: 'gettext', tabId, params: { selector: 'body' } },
    { command: 'gethtml', tabId, params: { selector: 'body' } },
    { command: 'snapshot', tabId, params: { filter: 'interactive' } },
  ];
  const commands: CommandSpec[] = [];
  for (let i = 0; i < count; i++) {
    const kind = kinds[i % kinds.length];
    commands.push({
      ...kind,
      params: kind.params ? { ...kind.params } : undefined,
    });
  }
  return commands;
}

class Inbound {
  private ws!: WebSocket;
  private readonly waiters = new Map<
    string,
    { resolve: (env: Envelope) => void; reject: (err: Error) => void }
  >();

  static async connect(url: string): Promise<Inbound> {
    const client = new Inbound();
    await new Promise<void>((resolve, reject) => {
      const ws = new WebSocket(url);
      ws.onopen = () => {
        client.ws = ws;
        resolve();
      };
      ws.onerror = () => reject(new Error(`cannot connect to ${url}`));
      ws.onmessage = (event: MessageEvent) => {
        const env = JSON.parse(String(event.data)) as Envelope;
        const waiter = client.waiters.get(env.id);
        if (waiter) {
          client.waiters.delete(env.id);
          waiter.resolve(env);
        }
      };
    });
    return client;
  }

  send(
    command: CommandSpec,
    browserId: string,
    timeoutMs: number,
  ): Promise<Envelope> {
    const id = crypto.randomUUID();
    const payload = {
      command: command.command,
      tabId: command.tabId ?? 0,
      params: command.params ?? {},
    };
    const envelope: Envelope = {
      id,
      type: 'command',
      browserId,
      payload,
      timestamp: Date.now(),
      timeoutMs,
    };
    return new Promise<Envelope>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.waiters.delete(id);
        reject(
          new Error(
            `timeout: no response for ${command.command} within ${timeoutMs}ms`,
          ),
        );
      }, timeoutMs);
      this.waiters.set(id, {
        resolve: (env) => {
          clearTimeout(timer);
          resolve(env);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
      });
      this.ws.send(JSON.stringify(envelope));
    });
  }

  sendBatch(
    commands: CommandSpec[],
    budgetMs: number,
    browserId: string,
    timeoutMs: number,
  ): Promise<Envelope> {
    const id = crypto.randomUUID();
    const envelope: Envelope = {
      id,
      type: 'command',
      browserId,
      payload: { command: 'batch', tabId: 0, params: { budgetMs, commands } },
      timestamp: Date.now(),
      timeoutMs,
    };
    return new Promise<Envelope>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.waiters.delete(id);
        reject(
          new Error(`timeout: no response for batch within ${timeoutMs}ms`),
        );
      }, timeoutMs);
      this.waiters.set(id, {
        resolve: (env) => {
          clearTimeout(timer);
          resolve(env);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
      });
      this.ws.send(JSON.stringify(envelope));
    });
  }

  close(): void {
    this.ws.close();
  }
}

function payloadOf(env: Envelope): {
  status?: string;
  error?: string;
  message?: string;
} {
  const payload = env.payload as Record<string, unknown> | undefined;
  if (!payload) return {};
  return {
    status: typeof payload.status === 'string' ? payload.status : undefined,
    error: typeof payload.error === 'string' ? payload.error : undefined,
    message: typeof payload.message === 'string' ? payload.message : undefined,
  };
}

function median(values: number[]): number {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = sorted.length >> 1;
  return sorted.length % 2 === 1
    ? sorted[mid]
    : (sorted[mid - 1] + sorted[mid]) / 2;
}

async function main(): Promise<void> {
  const opts = parseArgs(process.argv.slice(2));
  const commands = scenario(opts.tab, opts.count);
  const client = await Inbound.connect(opts.server);

  const oneByOneRounds: number[] = [];
  const oneByOnePerCommand: number[][] = [];
  const batchRounds: number[] = [];
  let batchError: string | null = null;
  let batchStates: string[] = [];

  for (let round = 0; round < opts.repeat; round++) {
    // Warm-up is inside the first round: the first command after an idle
    // connection pays for a service worker waking up, and that cost belongs
    // to the scenario, not to the batch.
    const perCommand: number[] = [];
    const started = performance.now();
    for (const command of commands) {
      const t0 = performance.now();
      const env = await client.send(command, opts.browser, opts.timeoutMs);
      const status = payloadOf(env).status;
      if (status === 'error') {
        throw new Error(
          `command ${command.command} failed: ${payloadOf(env).message ?? payloadOf(env).error}`,
        );
      }
      perCommand.push(performance.now() - t0);
    }
    oneByOneRounds.push(performance.now() - started);
    oneByOnePerCommand.push(perCommand);

    const b0 = performance.now();
    try {
      const env = await client.sendBatch(
        commands,
        30000,
        opts.browser,
        opts.timeoutMs,
      );
      batchRounds.push(performance.now() - b0);
      const payload = env.payload as Record<string, unknown> | undefined;
      const data = payload?.data as Record<string, unknown> | undefined;
      const results = (data?.results ?? []) as { state?: string }[];
      batchStates = results.map((r) => r.state ?? '?');
      if (payload?.status === 'error') {
        batchError = String(
          payload.message ?? payload.error ?? 'unknown error',
        );
      }
    } catch (err) {
      batchError = err instanceof Error ? err.message : String(err);
    }
  }
  client.close();

  const oneByOne = median(oneByOneRounds);
  const batch = batchRounds.length > 0 ? median(batchRounds) : 0;
  const perCommandMedians = commands.map((_, i) =>
    median(oneByOnePerCommand.map((round) => round[i] ?? 0)),
  );

  const result = {
    commands: commands.length,
    repeat: opts.repeat,
    roundTrips: { oneByOne: commands.length, batch: batchError ? null : 1 },
    bridgeMs: {
      oneByOne: Number(oneByOne.toFixed(1)),
      batch: batchRounds.length > 0 ? Number(batch.toFixed(1)) : null,
      saved:
        batchRounds.length > 0 ? Number((oneByOne - batch).toFixed(1)) : null,
      speedup:
        batchRounds.length > 0 ? Number((oneByOne / batch).toFixed(2)) : null,
    },
    perCommandMs: perCommandMedians.map((ms) => Number(ms.toFixed(1))),
    batchStates,
    batchError,
  };

  if (opts.json) {
    process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
    return;
  }

  console.log(
    `Browser: ${opts.browser}   tab: ${opts.tab}   rounds: ${opts.repeat}`,
  );
  console.log('');
  console.log(`  ${commands.length} commands, one envelope each`);
  console.log(`    round trips   : ${result.roundTrips.oneByOne}`);
  console.log(
    `    bridge wall   : ${result.bridgeMs.oneByOne} ms  (median of ${opts.repeat})`,
  );
  console.log(
    `    per command   : ${result.perCommandMs.map((ms) => `${ms}ms`).join(', ')}`,
  );
  console.log('');
  if (batchError) {
    console.log(`  ${commands.length} commands, one batch`);
    console.log(`    round trips   : 1`);
    console.log(`    bridge wall   : failed — ${batchError}`);
    console.log('');
    console.log(
      '  The batch leg needs an extension that knows the batch command.',
    );
    console.log(
      '  Reload the extension in chrome://extensions and run it again.',
    );
  } else {
    console.log(`  ${commands.length} commands, one batch`);
    console.log(`    round trips   : 1`);
    console.log(
      `    bridge wall   : ${result.bridgeMs.batch} ms  (median of ${opts.repeat})`,
    );
    console.log(`    member states : ${batchStates.join(', ')}`);
    console.log('');
    console.log(
      `  Bridge saved   : ${result.bridgeMs.saved} ms  (${result.bridgeMs.speedup}x)`,
    );
    console.log(
      `  Round trips    : ${commands.length} -> 1, so ${commands.length - 1} LLM inferences disappear.`,
    );
    console.log(
      '                   At 1-3s per inference that is the saving that matters;',
    );
    console.log(
      '                   the bridge milliseconds are the smaller half of it.',
    );
  }
}

main().catch((err: unknown) => {
  process.stderr.write(`${err instanceof Error ? err.message : String(err)}\n`);
  process.exit(1);
});
