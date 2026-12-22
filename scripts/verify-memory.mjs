// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Run from the repository root with Node 24 after bun run build:extension.
// The isolated Chrome page runs the built content script. The test replaces
// extension transport, not the CLI, control plane, DOM engine or learner.

import assert from 'node:assert/strict';
import { execFile, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';

const exec = promisify(execFile);
const dir = mkdtempSync(`${tmpdir()}/bb-test-`);
const bin = `${dir}/bridge`;
const ports = [];
for (let i = 0; i < 4; i++) {
  const listener = createServer();
  await new Promise((resolve) => listener.listen(0, '127.0.0.1', resolve));
  ports.push(listener);
}
const [inbound, browser, mcp, page] = ports.map(
  (listener) => listener.address().port,
);
for (const listener of ports) listener.close();
const env = {
  ...process.env,
  BB_HOME: dir,
  BRIDGE_WS_PORT: String(inbound),
  BRIDGE_LOCAL_PORT: String(browser),
  BRIDGE_MCP_PORT: String(mcp),
  BRIDGE_MEMORY_API_KEY: '',
};
const host = `http://127.0.0.1:${browser}`;
let daemon, chrome, socket, server;
try {
  await exec('go', [
    '-C',
    'apps/bridge-core',
    'build',
    '-o',
    bin,
    './cmd/bridge',
  ]);
  daemon = spawn(bin, ['serve'], {
    env,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  async function api(route, data) {
    const res = await fetch(
      `${host}/api/${route}`,
      data
        ? {
            method: 'POST',
            headers: { 'content-type': 'application/json' },
            body: JSON.stringify(data),
          }
        : {},
    );
    return (await res.json()).data;
  }
  for (let i = 0; i < 100; i++) {
    if (daemon.exitCode !== null) throw Error('daemon exited');
    try {
      await api('status');
      break;
    } catch {
      await sleep(50);
    }
  }
  const { code } = await api('pair/start', {});
  const { token } = await api('pair/confirm', { code });
  const { browserId } = await api('status');
  socket = new WebSocket(`ws://127.0.0.1:${browser}`, token);
  const queue = [];
  const requests = [];
  let generation = 0;
  let reloadBeforeTree = false;
  server = createServer(async (req, res) => {
    if (req.url === '/command') {
      res.setHeader('cache-control', 'no-store');
      res.end(JSON.stringify(queue.shift() ?? null));
    } else if (req.url === '/done') {
      let b = '';
      for await (const x of req) b += x;
      const { id, payload } = JSON.parse(b);
      socket.send(JSON.stringify({ id, browserId, type: 'response', payload }));
      res.end('ok');
    } else if (req.url === '/content.js') {
      res.setHeader('content-type', 'text/javascript');
      res.end(readFileSync('apps/extension/dist/content.js'));
    } else {
      if (req.url !== '/') {
        res.end();
        return;
      }
      generation++;
      res.setHeader('content-type', 'text/html; charset=utf-8');
      res.end(
        '<html><body><table>' +
          Array.from(
            { length: 30 },
            (_, i) =>
              '<tr class="zA" role="row"><td>Sender ' +
              (i + generation) +
              '</td><td data-thread-id="private-' +
              i +
              '">Subject ' +
              (i + generation) +
              '</td><td>12:30</td><td><button>Star</button></td></tr>',
          ).join('') +
          '</table>' +
          `
<script>
window.chrome.runtime={onMessage:{addListener(fn){window.handle=fn}}}
</script><script src="/content.js"></script><script>
async function run(){
const e=await (await fetch('/command')).json()
if(e){
 if(e.action==='fresh'){location.reload();return}
 if(e.action==='change'){location.hash='sent'}
 else {
 const payload=await new Promise(resolve=>handle({type:'command',payload:e.payload},{},resolve))
 await fetch('/done',{method:'POST',body:JSON.stringify({id:e.id,payload})})
 }}
setTimeout(run,12)
}
run()
</script></body></html>`,
      );
    }
  });
  await new Promise((resolve) => server.listen(page, '127.0.0.1', resolve));
  socket.onmessage = (e) => {
    const msg = JSON.parse(e.data);
    if (msg.type === 'command') {
      requests.push(msg.payload.params);
      if (reloadBeforeTree && msg.payload.params.filter === 'interactive') {
        reloadBeforeTree = false;
        queue.push({ action: 'fresh' });
      }
      queue.push(msg);
    }
  };
  if (socket.readyState !== 1)
    await new Promise((resolve) => (socket.onopen = resolve));
  socket.send(
    JSON.stringify({
      type: 'event',
      id: crypto.randomUUID(),
      browserId,
      payload: { event: 'register', browserId },
    }),
  );
  chrome = spawn(
    process.env.CHROME_BIN ||
      '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    [
      '--headless',
      '--disable-background-networking',
      '--no-first-run',
      '--no-default-browser-check',
      '--disable-gpu',
      `--user-data-dir=${dir}/Chrome`,
      `http://127.0.0.1:${page}/#inbox`,
    ],
    { stdio: 'ignore' },
  );
  let chars = 0;
  const cli = async (args, fail = false, human = false) => {
    let result;
    try {
      result = await exec(
        bin,
        [
          '--server',
          `ws://127.0.0.1:${inbound}`,
          '--browser',
          browserId,
          '--tab',
          '1',
          ...(human ? [] : ['--json']),
          ...args,
        ],
        { env },
      );
    } catch (e) {
      if (!fail) throw e;
      result = e;
    }
    chars += Array.from(result.stdout).length;
    if (human) return result.stdout;
    const r = JSON.parse(result.stdout);
    assert.equal(r.status === 'error', fail);
    return r;
  };
  const full = () =>
    cli(['snapshot', '--filter', 'full', '--max-chars', '80000']);
  const sel = 'tr:has([data-thread-id])';
  const empty = await cli(['snapshot']);
  assert.ok(empty.snapshot && !empty.recommendations);
  assert.equal(requests.length, 2);
  assert.ok(requests[0]._context);
  assert.equal(requests[1].documentId, empty.documentId);
  assert.equal(requests[1].filter, 'interactive');
  console.log(
    'PASS empty store: one CLI call, probe then document-bound interactive tree',
  );
  chars = 0;
  const a = await full();
  const baseline = chars;
  const b = await cli(['snapshot', '--filter', 'full', '--selector', sel]);
  assert.ok(
    a.operationId &&
      b.operationId &&
      a.documentId === b.documentId &&
      b.learningOpportunity,
  );
  assert.ok(!JSON.stringify(b).includes('_memory'));
  console.log(
    'PASS Chrome synthetic inbox / 30 rows / full chars',
    a.snapshot.length,
    'scoped chars',
    b.snapshot.length,
    'prompt',
    b.learningOpportunity,
  );
  const fb = (id, ...rest) =>
    cli(['memory', 'feedback', id, 'success', ...rest]);
  const c = await fb(b.operationId, '--purpose', 'Read first conversation');
  assert.equal(c.status, 'candidate');
  console.log('PASS CLI discovery ->', c.status);
  console.log(
    'CLI stdout chars / full baseline',
    baseline,
    'discovery including full, scoped and feedback',
    chars,
  );
  chars = 0;
  queue.push({ action: 'fresh' });
  for (let attempt = 0; attempt < 100 && generation < 2; attempt++)
    await sleep(30);
  assert.equal(generation, 2);
  const next = await cli(['snapshot']);
  assert.notEqual(next.documentId, a.documentId);
  assert.ok(next.snapshot && next.recommendations[0].status === 'candidate');
  const r = next.recommendations[0].recallId;
  assert.ok(r);
  const read = await cli(['snapshot', '--recall-id', r]);
  for (const field of ['Sender 2', 'Subject 2', '12:30', 'Star']) {
    assert.ok(read.snapshot.includes(field), field);
  }
  assert.ok(!read.snapshot.includes('Subject 3'));
  const f = await fb(read.operationId);
  assert.equal(f.status, 'verified');
  console.log(
    'PASS new document with reordered inbox / sender + subject + time + star match /',
    f.status,
  );
  console.log(
    'CLI stdout chars / repeat including interactive, scoped recall and feedback',
    chars,
  );
  for (const args of [['snapshot'], ['snapshot', '--filter', 'auto']]) {
    const before = requests.length;
    const context = await cli(args);
    assert.equal(requests.length, before + 1);
    assert.equal(context.mode, 'context');
    assert.ok(
      !('snapshot' in context) &&
        !('_memory' in context) &&
        context.documentId === next.documentId,
    );
    assert.equal(context.recommendations[0].status, 'verified');
    assert.ok(context.recommendations[0].recallId);
    console.log(
      'PASS verified auto: one extension request, interactive vs context JSON chars',
      JSON.stringify(next).length,
      JSON.stringify(context).length,
    );
  }
  const forced = await cli(['snapshot', '--filter', 'interactive']);
  assert.equal(forced.snapshot, next.snapshot);
  assert.ok((await full()).snapshot.includes('Subject 2'));
  assert.ok((await cli(['snapshot', '--selector', sel])).snapshot);
  console.log('PASS forced interactive, full and scoped reads return trees');
  const search = await cli(['memory', 'search', '127.0.0.1', 'first']);
  const duplicate = await cli([
    'snapshot',
    '--recall-id',
    search.recommendations[0].recallId,
  ]);
  assert.equal((await fb(duplicate.operationId)).counted, false);
  console.log('PASS second recall ID in same document: no duplicate credit');
  for (const cmd of ['gettext', 'gethtml']) {
    const data = await cli([cmd, sel]);
    assert.ok(data.operationId);
    await fb(data.operationId, '--purpose', `Read first ${cmd}`);
    const hits = await cli(['memory', 'search', '127.0.0.1', cmd]);
    const second = await cli([
      cmd,
      '--recall-id',
      hits.recommendations[0].recallId,
    ]);
    assert.equal(second[cmd.slice(3)], data[cmd.slice(3)]);
    console.log('PASS', cmd, 'replayed content matches');
  }
  assert.match(await cli(['snapshot'], false, true), /operationId: op_/);
  const denied = await cli(['snapshot', '--recall-id', 'r_unknown'], true);
  assert.ok(!denied.snapshot && denied.message.includes('stale recall'));
  const mismatch = await cli(['gettext', '--recall-id', r], true);
  assert.ok(!mismatch.text);
  console.log('PASS unknown ID and wrong command rejected before dispatch');
  queue.push({ action: 'change' });
  const stale = await cli(['snapshot', '--recall-id', r], true);
  assert.match(stale.message, /Stale recall view/);
  assert.ok(stale.operationId && !stale.snapshot);
  console.log(
    'PASS same-document inbox -> sent: rejected; failure includes operationId',
  );
  const changed = await cli(['snapshot']);
  assert.ok(changed.snapshot && !changed.recommendations);
  console.log('PASS same host, different route: auto returns a tree');
  reloadBeforeTree = true;
  const moved = await cli(['snapshot'], true);
  assert.match(moved.message, /stale documentId/);
  assert.ok(!moved.snapshot && generation === 3);
  console.log(
    'PASS navigation between probe and fallback: stale document rejected',
  );

  // Admission rules, explicit eligibility and feedback error taxonomy
  // (ADR-0062, ADR-0063) on the same synthetic inbox task. Only safe reason
  // codes are aggregated — never selectors, purposes or page text.
  const metrics = {
    tasks: 0,
    correct: 0,
    submissions: 0,
    candidates: 0,
    rejections: {},
  };
  const checkTask = (ok) => {
    metrics.tasks++;
    if (ok) metrics.correct++;
  };
  const submit = async (id, expectError, ...rest) => {
    metrics.submissions++;
    const r = await cli(
      ['memory', 'feedback', id, 'success', ...rest],
      expectError,
    );
    if (r.status === 'candidate') metrics.candidates++;
    if (r.status === 'error') {
      const key = r.reason ? `${r.error}/${r.reason}` : r.error;
      metrics.rejections[key] = (metrics.rejections[key] || 0) + 1;
    }
    return r;
  };

  const fullRead = await cli(['snapshot', '--filter', 'full']);
  checkTask(
    fullRead.learningEligibility === 'none' &&
      fullRead.learningReason === 'whole_page',
  );
  assert.equal(
    (await submit(fullRead.operationId, true, '--purpose', 'Read first row'))
      .error,
    'read_not_learnable',
  );

  // Same row, two selectors: class and standard ARIA role, with no prompt.
  const byClass = await cli(['gethtml', 'tr.zA']);
  const byRole = await cli(['gethtml', 'tr[role="row"]']);
  checkTask(
    byClass.html === byRole.html &&
      /Subject \d+/.test(byRole.html) &&
      byRole.html.includes('Star'),
  );
  assert.equal(byClass.learningEligibility, 'candidate');
  assert.equal(byRole.learningEligibility, 'candidate');
  assert.equal(byRole.learningOpportunity, undefined);

  // Non-allowlisted attribute value is refused with a distinct reason.
  const byValue = await cli(['gethtml', 'td[data-thread-id="private-0"]']);
  checkTask(
    byValue.learningEligibility === 'none' &&
      byValue.learningReason === 'attribute_value',
  );
  assert.equal(
    (await submit(byValue.operationId, true, '--purpose', 'Read first row'))
      .reason,
    'attribute_value',
  );

  // Unknown operation is distinct from eligibility and purpose errors.
  assert.equal(
    (await submit('op_expired', true, '--purpose', 'Read first row')).error,
    'unknown_operation',
  );

  // Missing/invalid purpose -> retry the SAME operationId with punctuation + digits.
  assert.equal(
    (await submit(byRole.operationId, true)).error,
    'purpose_required',
  );
  assert.equal(
    (
      await submit(
        byRole.operationId,
        true,
        '--purpose',
        'Read alice@example.com',
      )
    ).reason,
    'disallowed_characters',
  );
  assert.equal(
    (await submit(byRole.operationId, true, '--purpose', 'Read thread 18f2a9c'))
      .reason,
    'identifier_like',
  );
  assert.equal(
    (
      await submit(
        byRole.operationId,
        false,
        '--purpose',
        "Read the first email's subject.",
      )
    ).status,
    'candidate',
  );
  assert.equal(
    (await submit(byClass.operationId, false, '--purpose', '读取前 3 封邮件。'))
      .status,
    'candidate',
  );

  assert.ok(metrics.tasks >= 3 && metrics.correct === metrics.tasks);
  console.log(
    'PASS eligibility, role/purpose admission, distinct error codes and same-ID retry',
  );
  console.log(
    'Synthetic retest metrics:',
    JSON.stringify({
      taskCorrectness: `${metrics.correct}/${metrics.tasks}`,
      submissionAttempts: metrics.submissions,
      candidateCreationSuccessRate: `${metrics.candidates}/${metrics.submissions}`,
      rejectionReasons: metrics.rejections,
    }),
  );

  const card = readFileSync(`${dir}/data/cards/127.0.0.1.json`, 'utf8');
  assert.ok(
    !['Sender 2', 'Subject 2', 'private-', next.documentId, '#inbox'].some(
      (v) => card.includes(v),
    ),
  );
  const offline = await cli(['memory', 'show', '127.0.0.1'], false, true);
  assert.ok(offline.includes('Read first conversation'));
  const trace = readFileSync(`${dir}/data/stream.jsonl`, 'utf8');
  for (const event of [
    'knowledge_shown',
    'knowledge_adopted',
    'knowledge_feedback',
  ])
    assert.ok(trace.includes(event));
  console.log(
    'PASS offline card and recommendation, adoption and validation traces',
  );
  console.log(
    'PASS persisted card excludes fixture content, raw thread IDs, route and document IDs',
  );
} finally {
  socket?.close();
  server?.close();
  server?.closeAllConnections();
  for (const child of [chrome, daemon]) child?.kill();
  await sleep(600);
  rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
}
