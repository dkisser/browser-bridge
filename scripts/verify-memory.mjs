// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Run from the repository root with Node 24 and a Go toolchain:
//   node scripts/verify-memory.mjs
//
// It checks the memory behaviour ADR-0064 describes: a snapshot returns
// observation and nothing else, memory reaches an agent only by pull, and a
// read strategy can be executed directly — by recall id or by its stored
// structural selector — without observing the page first.
//
// No browser is involved. This script plays the part of the extension over
// the browser WebSocket: it answers each command with a synthetic page and
// the observation the control plane needs, and it enforces the same recall
// recheck the real extension does (same host, same path, same landmark
// mask). Everything else — the CLI, the control plane, the store, the
// learning path — is the real thing.

import assert from 'node:assert/strict';
import { execFile, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';

const exec = promisify(execFile);
const dir = mkdtempSync(`${tmpdir()}/bb-verify-`);
const bin = `${dir}/bridge`;

// Three free ports: the inbound WebSocket the CLI talks to, the browser
// WebSocket this script connects to as the extension, and the MCP port.
const listeners = [];
for (let i = 0; i < 3; i++) {
  const listener = createServer();
  await new Promise((resolve) => listener.listen(0, '127.0.0.1', resolve));
  listeners.push(listener);
}
const [inbound, browser, mcp] = listeners.map((l) => l.address().port);
for (const l of listeners) l.close();

const env = {
  ...process.env,
  BB_HOME: dir,
  BRIDGE_WS_PORT: String(inbound),
  BRIDGE_LOCAL_PORT: String(browser),
  BRIDGE_MCP_PORT: String(mcp),
};

// The one page this script serves. The host is the loopback address the
// page server runs on, so it is also the host the strategies are filed
// under.
const page = {
  host: '127.0.0.1',
  path: '/inbox',
  landmarks: 'list,row',
  document: 'doc-1',
  view: 'view-1',
};
const pageURL = () => `http://127.0.0.1:${browser}${page.path}`;
const ROW_TEXT = 'Sender 1\nSubject 1\n12:30\nStar';
const ROW_HTML =
  '<tr class="zA"><td>Sender 1</td><td data-thread-id="private-1">Subject 1</td></tr>';
const TREE = '[e1] link "Inbox"\n[e2] button "Star"';
// ADR-0065 admits a class or a role equality, not an attribute-presence
// test, so the learned selector is one the current rules accept.
const SELECTOR = 'tr.zA';

// A pull with no strategies reports them as a null list, not an empty one.
const strategiesOf = (pull) => pull.strategies ?? [];

// Every command the control plane dispatched, so the script can assert on
// what the browser was actually asked to do.
const dispatched = [];

// fakeBrowser is the extension's half of the contract. The recall recheck
// below is the one the real extension performs before it reads anything
// (ADR-0055): same host, same path, same landmark mask. A strategy that
// does not apply costs a refusal, and the refusal is never widened into a
// whole-page read.
function fakeBrowser(command, params) {
  dispatched.push({ command, params });
  if (params._recall === true) {
    if (
      !['snapshot', 'gettext', 'gethtml'].includes(command) ||
      params.expected !== undefined ||
      params._scope_host !== page.host ||
      params._scope_path !== page.path ||
      params._landmarks !== page.landmarks
    ) {
      return {
        status: 'error',
        error:
          'Recalled strategy does not apply to this page. Observe the page again.',
      };
    }
  }
  const data = {
    _memory: {
      document: page.document,
      view: page.view,
      landmarks: page.landmarks,
      url: pageURL(),
      matched: true,
    },
  };
  if (command === 'gettext') data.text = ROW_TEXT;
  else if (command === 'gethtml') data.html = ROW_HTML;
  else if (command === 'navigate') data.url = pageURL();
  else if (command === 'snapshot') {
    data.snapshot = TREE;
    data.mode = 'tree';
    data.title = 'Inbox';
    data.url = pageURL();
    data.documentId = page.document;
    data.truncated = false;
    data.nodes_total = 2;
    data.nodes_emitted = 2;
    data.tier = 1;
  }
  return { status: 'ok', data };
}

let daemon, socket;
try {
  try {
    await exec('go', [
      '-C',
      'apps/bridge-core',
      'build',
      '-o',
      bin,
      './cmd/bridge',
    ]);
  } catch (e) {
    console.error('could not build the control plane:', e.message);
    console.error(
      'a Go toolchain is required: go -C apps/bridge-core build ./cmd/bridge',
    );
    process.exit(1);
  }
  daemon = spawn(bin, ['serve'], {
    env,
    stdio: ['ignore', 'ignore', 'inherit'],
  });

  async function api(route, data) {
    const res = await fetch(
      `http://127.0.0.1:${browser}/api/${route}`,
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

  let up = false;
  for (let i = 0; i < 200; i++) {
    if (daemon.exitCode !== null) {
      console.error('the control plane exited before it came up');
      process.exit(1);
    }
    try {
      await api('status');
      up = true;
      break;
    } catch {
      await sleep(50);
    }
  }
  if (!up) {
    console.error('the control plane did not answer on its port in time');
    process.exit(1);
  }

  const { code } = await api('pair/start', {});
  const { token } = await api('pair/confirm', { code });
  const { browserId } = await api('status');

  // The extension side of the bridge: this script, not a browser.
  socket = new WebSocket(`ws://127.0.0.1:${browser}`, token);
  socket.onmessage = (e) => {
    const msg = JSON.parse(e.data);
    if (msg.type !== 'command') return;
    const { command, params } = msg.payload ?? {};
    const result = fakeBrowser(command, params ?? {});
    socket.send(
      JSON.stringify({
        id: msg.id,
        browserId,
        type: 'response',
        payload: result,
      }),
    );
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
    if (human) return result.stdout;
    const r = JSON.parse(result.stdout);
    assert.equal(r.status === 'error', fail);
    return r;
  };

  // The service-side pull. It is the one that mints recall ids, because a
  // recall id is a lease in the running daemon. The CLI cannot do it — it
  // reads the store in its own process — so this asks the control plane
  // directly, over the same WebSocket the CLI uses.
  const pull = (host, url) =>
    new Promise((resolve, reject) => {
      const ws = new WebSocket(`ws://127.0.0.1:${inbound}`);
      const id = crypto.randomUUID();
      const timer = setTimeout(() => {
        ws.close();
        reject(new Error('the pull timed out'));
      }, 10000);
      ws.onopen = () =>
        ws.send(
          JSON.stringify({
            id,
            type: 'command',
            browserId,
            timestamp: Date.now(),
            timeoutMs: 10000,
            payload: {
              command: 'memory:search',
              tabId: 1,
              params: { host, url },
            },
          }),
        );
      ws.onmessage = (e) => {
        const msg = JSON.parse(e.data);
        if (msg.id !== id) return;
        clearTimeout(timer);
        ws.close();
        const payload = msg.payload ?? {};
        if (payload.status === 'error') {
          reject(new Error(payload.message || payload.error || 'pull failed'));
          return;
        }
        resolve(
          typeof payload.data === 'string'
            ? JSON.parse(payload.data)
            : payload.data,
        );
      };
      ws.onerror = () => {
        clearTimeout(timer);
        reject(new Error('could not reach the control plane'));
      };
    });

  // 1. A snapshot returns observation and nothing else.
  const shot = await cli(['snapshot']);
  assert.ok(shot.snapshot && shot.documentId && shot.url);
  const carried = [
    'recommendations',
    'siteNote',
    'map',
    'failures',
    'procedures',
    '_memory',
  ].filter((key) => key in shot);
  assert.ok(
    carried.length === 0,
    `a snapshot must carry observation and nothing else, but it still carries: ${carried.join(', ')}`,
  );
  const snapshotCall = dispatched.at(-1);
  assert.ok(snapshotCall.params.filter !== 'auto');
  console.log(
    'PASS snapshot: observation only, no site knowledge, no auto filter',
  );

  // 2. A scoped read is eligible, and the report creates a candidate.
  const read = await cli(['gettext', SELECTOR]);
  assert.equal(read.text, ROW_TEXT);
  if (!read.operationId) {
    throw new Error(
      'the read result carries no operation_id, so the learning plumbing is not ' +
        'reaching the client — every step after this one depends on it',
    );
  }
  assert.equal(read.learningEligibility, 'candidate');
  assert.equal(read.learningReason, 'structural_css');
  const fb = await cli([
    'memory',
    'feedback',
    read.operationId,
    'success',
    '--purpose',
    'Read the first row',
  ]);
  assert.equal(fb.status, 'candidate');
  assert.equal(fb.counted, true);
  console.log(
    'PASS scoped read -> operation id -> explicit success -> candidate',
  );

  // 3. The pull: strategies for a host, narrowed to one page view, with
  //    the conditions labelled unverified.
  const shown = await cli(['memory', 'show', page.host, pageURL()]);
  assert.equal(shown.pull.matched, true);
  assert.equal(shown.pull.view, page.path);
  assert.equal(strategiesOf(shown.pull).length, 1);
  const strategy = strategiesOf(shown.pull)[0];
  assert.equal(strategy.purpose, 'Read the first row');
  assert.equal(strategy.command, 'gettext');
  assert.equal(strategy.selector, SELECTOR);
  assert.equal(strategy.status, 'candidate');
  assert.equal(strategy.conditionsVerified, false);
  assert.equal(strategy.landmarks, page.landmarks);
  assert.equal(strategy.recallId, undefined);
  const rendered = await cli(
    ['memory', 'show', page.host, pageURL()],
    false,
    true,
  );
  assert.match(rendered, /learned read strategies/);
  assert.match(rendered, /conditions are unverified/);
  assert.match(rendered, /conditions \(unverified\)/);
  assert.match(rendered, /Read the first row/);
  assert.ok(!rendered.includes('recall_id'));
  console.log(
    'PASS pull: one page view, conditions unverified, no recall id on the CLI',
  );

  // 4. A pull without a url returns every strategy, labelled as matched to
  //    no page; a pull for a page nothing is scoped to says so.
  const all = await cli(['memory', 'show', page.host]);
  assert.equal(all.pull.matched, false);
  assert.equal(strategiesOf(all.pull).length, 1);
  const elsewhere = await cli([
    'memory',
    'show',
    page.host,
    `http://127.0.0.1:${browser}/sent`,
  ]);
  assert.equal(strategiesOf(elsewhere.pull).length, 0);
  assert.match(elsewhere.pull.note, /no strategy is scoped to this page/);
  console.log('PASS pull without a url: every strategy, matched to no page');

  // 5. The service-side pull mints a recall id for the same page view.
  const live = await pull(page.host, pageURL());
  assert.equal(live.matched, true);
  assert.equal(strategiesOf(live).length, 1);
  const recallId = strategiesOf(live)[0].recallId;
  assert.ok(recallId);
  assert.equal(live.strategies[0].conditionsVerified, false);
  console.log(
    'PASS service pull: a recall id for the page view, conditions unverified',
  );

  // 6. The strategy executes directly, without observing first, and the
  //    recheck rides along with it.
  const executed = await cli(['gettext', '--recall-id', recallId]);
  assert.equal(executed.text, ROW_TEXT);
  assert.equal(executed.learningEligibility, 'recall_only');
  const call = dispatched.at(-1);
  assert.equal(call.params._recall, true);
  assert.equal(call.params.selector, SELECTOR);
  assert.equal(call.params._scope_host, page.host);
  assert.equal(call.params._scope_path, page.path);
  assert.equal(call.params._landmarks, page.landmarks);
  console.log(
    'PASS recall execution: scoped read, host/path/landmark recheck attached',
  );

  // 7. The adoption is reported and the strategy becomes verified.
  const adopted = await cli([
    'memory',
    'feedback',
    executed.operationId,
    'success',
  ]);
  assert.equal(adopted.status, 'verified');
  assert.equal(adopted.counted, true);
  const after = await cli(['memory', 'show', page.host, pageURL()]);
  assert.equal(strategiesOf(after.pull)[0].status, 'verified');
  console.log('PASS adoption: an explicit success over a recall verifies it');

  // 8. A strategy that does not match is refused, never widened.
  const saved = page.landmarks;
  page.landmarks = 'list';
  const refused = await cli(['gettext', '--recall-id', recallId], true);
  assert.ok(!refused.text);
  assert.match(refused.message, /does not apply to this page/);
  const refusedCall = dispatched.at(-1);
  assert.equal(refusedCall.params.selector, SELECTOR);
  assert.ok(!('snapshot' in refusedCall.params));
  page.landmarks = saved;
  console.log(
    'PASS mismatch: the read is refused and stays scoped to its selector',
  );

  // 9. A landing carries the pointer, and only the pointer.
  const landing = await cli(['navigate', pageURL()], false, true);
  assert.match(landing, /learned read strategies/);
  assert.match(landing, /pull them with/);
  assert.ok(!landing.includes('Read the first row'));
  console.log('PASS landing: one pointer line, never the knowledge itself');

  // 10. The store holds no page text.
  const card = readFileSync(`${dir}/data/cards/${page.host}.json`, 'utf8');
  for (const secret of ['Subject 1', 'private-1', 'Sender 1']) {
    assert.ok(!card.includes(secret), `the store leaked ${secret}`);
  }
  console.log('PASS store: no page text, no row id, no subject on disk');

  // 11. The host is listed, and forgetting it works.
  const listed = await cli(['memory', 'list']);
  assert.ok(listed.some((row) => row.host === page.host));
  assert.equal(listed[0].strategies, 1);
  const removed = await cli(['memory', 'rm', page.host]);
  assert.equal(removed.removed, true);
  const gone = await cli(['memory', 'show', page.host]);
  assert.equal(strategiesOf(gone.pull).length, 0);
  assert.match(gone.pull.note, /no strategies have been learned/);
  console.log('PASS list and rm: the host is listed, then forgotten');
} catch (err) {
  // One line, no stack: this script is a check, and its output is read by a
  // human deciding what to fix next.
  const message = String(err?.message ?? err).split('\n')[0];
  console.error('FAIL', message);
  process.exitCode = 1;
} finally {
  socket?.close();
  daemon?.kill();
  await sleep(300);
  rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
}
