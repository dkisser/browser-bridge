// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import {
  type DomCommandResult,
  type DomCommandType,
  defaultMaxCharsForFilter,
  renderSnapshotTree,
  SENSITIVE_FIELD_RECHECK_ERROR,
  type SnapshotFilter,
  type SnapshotNode,
  type SnapshotRole,
  selectorNotFoundMessage,
  textContainerCandidatesHint,
  type WaitElementResult,
} from '@browser-bridge/shared';

interface DomCommand {
  command: DomCommandType;
  tabId?: number;
  params: Record<string, unknown>;
}

function querySelector(selector: string): Element {
  const el = document.querySelector(selector);
  if (!el) throw new Error(`Element not found: ${selector}`);
  return el;
}

// Fields that always need a one-time human approval before the agent may
// type into them. The policy preflight and the execution point below share
// this classifier, and the execution point re-runs it on the live element —
// a page that flips a field's type between the two checks cannot widen a
// preflight clear into an unapproved write.
function isSensitiveField(el: Element): boolean {
  return el.matches(
    'input[type="password"], [autocomplete^="cc-"], input[name*="card" i], input[id*="card" i], input[name*="cvv" i], input[name*="password" i], input[name*="passwd" i]',
  );
}

const SKIP_SUBTREE_TAGS = new Set([
  'SCRIPT',
  'STYLE',
  'HEAD',
  'NOSCRIPT',
  'TEMPLATE',
  'SVG',
  'MATH',
]);

// Matching by visible text used to read `el.textContent` on every element in a
// SHOW_ELEMENT walk. textContent concatenates the whole subtree, so a nested
// page paid O(N·depth) — quadratic on deep DOMs — on every selector miss.
// Instead walk text nodes only and climb from the matching run to the highest
// ancestor that still has the same text, which keeps the element-level result
// without ever materialising an ancestor's full subtree text repeatedly.
function querySelectorByText(text: string): Element {
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  let node: Node | null = walker.nextNode();
  while (node) {
    if ((node.textContent ?? '').trim() === text) {
      let best = node.parentElement;
      // The text run matching says nothing about its container: a button
      // holding `Save <span>now</span>` has a text node reading "Save" but
      // its full text is not the target. Only accept an element whose full
      // trimmed text is the target, then climb while that stays true.
      if (best && (best.textContent ?? '').trim() === text) {
        let current = best;
        while (current && current !== document.body) {
          const parent = current.parentElement;
          if (!parent) break;
          if ((parent.textContent ?? '').trim() === text) {
            best = parent;
            current = parent;
          } else {
            break;
          }
        }
        return best;
      }
    }
    node = walker.nextNode();
  }
  // A short text split across sibling nodes (e.g. `Save <span>changes</span>`)
  // has no single text node equal to the whole trim; fall back to the element
  // walk for that rare case. The common single-run case above is linear.
  const elements = document.createTreeWalker(
    document.body,
    NodeFilter.SHOW_ELEMENT,
  );
  let element = elements.nextNode() as Element | null;
  while (element) {
    if ((element.textContent ?? '').trim() === text) return element;
    element = elements.nextNode() as Element | null;
  }
  throw new Error(`Element with text not found: ${text}`);
}

const CANDIDATE_MIN_TEXT_CHARS = 400;
const CANDIDATE_MAX_COUNT = 5;
const CANDIDATE_TAGS = new Set(['MAIN', 'ARTICLE', 'SECTION']);

function describeCandidate(el: Element): string {
  if (el.id) return `#${el.id}`;
  const cls = (el.className?.toString().trim().split(/\s+/) ?? [])[0];
  return cls ? `${el.tagName.toLowerCase()}.${cls}` : el.tagName.toLowerCase();
}

function formatCharCount(n: number): string {
  return n >= 1000 ? `${Math.round(n / 100) / 10}K` : String(n);
}

// Memoised structural subtree text length. Reading el.innerText on every
// candidate forces layout and text extraction per element (O(N·depth) across
// nested divs, all on the error path); this computes each node's text length
// once and reuses it for ancestors. It counts text nodes only, skipping
// script/style-like subtrees, so hidden text still counts — the hint's
// character counts are an approximation of size, not a layout measurement.
function subtreeTextLength(
  el: Element,
  memo: WeakMap<Element, number>,
): number {
  const cached = memo.get(el);
  if (cached !== undefined) return cached;
  let length = 0;
  for (const child of Array.from(el.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) {
      length += (child.textContent ?? '').trim().length;
    } else if (child.nodeType === Node.ELEMENT_NODE) {
      const childEl = child as Element;
      if (SKIP_SUBTREE_TAGS.has(childEl.tagName)) continue;
      length += subtreeTextLength(childEl, memo);
    }
  }
  memo.set(el, length);
  return length;
}

// Leaf-most meaty text containers, for the not-found error: the agent just
// failed a selector, so hand it the observation instead of making it
// snapshot in a second round-trip. Smallest-first greedy accept skips
// wrappers that contain an already-kept container.
function textContainerCandidates(): string[] {
  const matches = document.querySelectorAll(
    'main, article, [role="main"], section, div',
  );
  const lengths = new WeakMap<Element, number>();
  const pool: { el: Element; length: number }[] = [];
  for (const el of Array.from(matches)) {
    const addressable =
      el.id ||
      el.className ||
      CANDIDATE_TAGS.has(el.tagName) ||
      el.getAttribute('role') === 'main';
    if (!addressable) continue;
    const length = subtreeTextLength(el, lengths);
    if (length < CANDIDATE_MIN_TEXT_CHARS) continue;
    pool.push({ el, length });
  }
  pool.sort((a, b) => a.length - b.length);
  const accepted: { el: Element; length: number }[] = [];
  for (const candidate of pool) {
    if (accepted.some((a) => candidate.el.contains(a.el))) continue;
    accepted.push(candidate);
  }
  return accepted
    .slice(-CANDIDATE_MAX_COUNT)
    .reverse()
    .map(
      (a) => `${describeCandidate(a.el)} (~${formatCharCount(a.length)} chars)`,
    );
}

// Keep identity private to this document. Only the latest successful walk
// supplies targets, and detached nodes must not be kept alive by the index.
// getRandomValues also works on non-secure HTTP pages.
const randomIdentity = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
const documentId = randomIdentity();
let viewId = randomIdentity();
let viewURL = '';
// A SPA can replace the current view without replacing the document.
// A small presence mask survives row reordering and changes in page text.
// It deliberately contains no names, counts, element IDs or attribute values.
function pageLandmarks() {
  return [
    'table,[role="grid"]',
    '[role="dialog"],dialog[open]',
    'article,[role="article"]',
    '[role="list"],ul,ol',
    'main,[role="main"]',
  ]
    .map((selector) => (document.querySelector(selector) ? '1' : '0'))
    .join('');
}
function currentView() {
  if (viewURL !== location.href) {
    viewURL = location.href;
    viewId = randomIdentity();
  }
  return viewId;
}
interface Binding {
  ref: string;
  signature: string;
}
const elementRefs = new WeakMap<Element, Binding>();
let nextRef = 1;
let snapshotTargets = new Map<string, WeakRef<Element>>();

function validateDocument(
  command: DomCommandType,
  params: DomCommand['params'],
) {
  const id = params.documentId;
  const observes =
    command === 'snapshot' ||
    command === 'gettext' ||
    command === 'gethtml' ||
    command === 'wait:element';
  const byRef =
    typeof params.selector === 'string' && params.selector.startsWith('@');
  if (observes && !byRef && (id === undefined || id === null)) return;
  if (id !== documentId) {
    throw new Error(
      'Missing or stale documentId. Take a fresh snapshot and verify the target.',
    );
  }
}

function semantics(el: Element) {
  const nativeRole = mapRole(el).role;
  const role = el.getAttribute('role') || nativeRole;
  const nameRole = role === 'button' || role === 'link' ? role : nativeRole;
  return {
    role,
    name: resolveName(el, nameRole) ?? '',
    href: el.tagName === 'A' ? (el as HTMLAnchorElement).href : '',
    type: el.getAttribute('type') ?? '',
  };
}

function signature(el: Element): string {
  const target = semantics(el);
  return JSON.stringify([
    el.tagName,
    target,
    el.getAttribute('name'),
    el.getAttribute('formaction'),
    el.getAttribute('aria-labelledby'),
    target.role === 'button' || target.role === 'link'
      ? textName(el.textContent)
      : undefined,
    el.getAttribute('title'),
    el.tagName === 'INPUT' && target.role === 'button'
      ? (el as HTMLInputElement).value
      : undefined,
  ]);
}

// Post-action facts compare the page at response time against a baseline
// captured while acting (ADR-0067). The URL baseline is always taken before
// the action; type and select pass the URL captured before their own write,
// since their semantics baseline is captured after it.
interface ActionBaseline {
  url: string;
  signature: string;
}

function captureBaseline(el: Element, url = location.href): ActionBaseline {
  return { url, signature: signature(el) };
}

function postActionFacts(
  el: Element,
  baseline: ActionBaseline,
): { url_changed: boolean; target_intact: boolean } {
  return {
    url_changed: location.href !== baseline.url,
    target_intact:
      el.getRootNode() === document && signature(el) === baseline.signature,
  };
}

function resolveSelector(selector: string, expected?: unknown): Element {
  const el = findTarget(selector);
  if (expected !== undefined) {
    const actual = semantics(el);
    if (
      !expected ||
      typeof expected !== 'object' ||
      Array.isArray(expected) ||
      Object.entries(expected).some(
        ([key, value]) =>
          !Object.hasOwn(actual, key) ||
          actual[key as keyof typeof actual] !== value,
      )
    ) {
      throw new Error(
        'Target does not match expected semantics. Take a fresh snapshot.',
      );
    }
  }
  return el;
}

function findTarget(selector: string): Element {
  if (selector.startsWith('@')) {
    const ref = selector.slice(1);
    if (!/^e\d+$/.test(ref)) {
      throw new Error(`Invalid ref selector: ${selector} (expected @e<N>)`);
    }
    const el = snapshotTargets.get(ref)?.deref();
    if (!el || el.getRootNode() !== document) {
      throw new Error(
        `Ref ${selector} not found on page. Take a fresh snapshot: use refs from the latest snapshot.`,
      );
    }
    const binding = elementRefs.get(el);
    if (binding?.ref !== ref || binding.signature !== signature(el)) {
      snapshotTargets.delete(ref);
      elementRefs.delete(el);
      throw new Error(
        `Ref ${selector} changed meaning. Take a fresh snapshot.`,
      );
    }
    return el;
  }
  try {
    return querySelector(selector);
  } catch {
    try {
      return querySelectorByText(selector);
    } catch {
      throw new Error(
        selectorNotFoundMessage(selector) +
          textContainerCandidatesHint(textContainerCandidates()),
      );
    }
  }
}

const MAX_VISITED_NODES = 20000;
const TEXT_INPUT_TYPES = new Set([
  'text',
  'search',
  'email',
  'url',
  'tel',
  'password',
  'number',
]);
const REF_ROLES = new Set<SnapshotRole>([
  'link',
  'button',
  'textbox',
  'checkbox',
  'combobox',
  'heading',
  'img',
  'table',
]);

interface WalkState {
  visited: number;
  targets: Map<string, WeakRef<Element>>;
  truncated: boolean;
}

function collapseWhitespace(value: string): string {
  return value.replace(/\s+/g, ' ').trim();
}

// Elements whose rendered boxes break the text flow onto a new line, for
// roots without innerText (SVG, MathML, detached nodes).
const BLOCK_LEVEL_TAGS = new Set([
  'ADDRESS',
  'ARTICLE',
  'ASIDE',
  'BLOCKQUOTE',
  'DD',
  'DETAILS',
  'DIALOG',
  'DIV',
  'DL',
  'DT',
  'FIELDSET',
  'FIGCAPTION',
  'FIGURE',
  'FOOTER',
  'FORM',
  'H1',
  'H2',
  'H3',
  'H4',
  'H5',
  'H6',
  'HEADER',
  'HGROUP',
  'HR',
  'LI',
  'MAIN',
  'NAV',
  'OL',
  'P',
  'PRE',
  'SECTION',
  'SUMMARY',
  'TABLE',
  'TBODY',
  'TD',
  'TFOOT',
  'TH',
  'THEAD',
  'TR',
  'UL',
]);

// Fallback for roots without innerText: one line per block-level box, with
// script/style and other non-content subtrees skipped. Unlike textContent,
// sibling blocks land on separate lines instead of being concatenated.
function extractText(root: Element): string {
  const lines: string[] = [];
  let line = '';
  const flush = () => {
    const trimmed = line.trim();
    if (trimmed !== '') lines.push(trimmed);
    line = '';
  };

  const visit = (node: Node): void => {
    if (node.nodeType === Node.TEXT_NODE) {
      const run = collapseWhitespace(node.textContent ?? '');
      if (run !== '') line = line === '' ? run : `${line} ${run}`;
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return;
    const el = node as Element;
    if (SKIP_SUBTREE_TAGS.has(el.tagName)) return;
    if (el.tagName === 'BR') {
      flush();
      return;
    }
    const block = BLOCK_LEVEL_TAGS.has(el.tagName);
    if (block) flush();
    for (const child of Array.from(el.childNodes)) visit(child);
    if (block) flush();
  };

  for (const child of Array.from(root.childNodes)) visit(child);
  flush();
  return lines.join('\n');
}

function mapRole(el: Element): { role: SnapshotRole; level?: number } {
  const tag = el.tagName.toLowerCase();
  if (/^h[1-6]$/.test(tag)) return { role: 'heading', level: Number(tag[1]) };
  if (tag === 'a' && el.hasAttribute('href')) return { role: 'link' };
  if (tag === 'button') return { role: 'button' };
  if (tag === 'textarea') return { role: 'textbox' };
  if (tag === 'select') return { role: 'combobox' };
  if (tag === 'img') return { role: 'img' };
  if (tag === 'ul' || tag === 'ol') return { role: 'list' };
  if (tag === 'li') return { role: 'listitem' };
  if (tag === 'table') return { role: 'table' };
  if (tag === 'tr') return { role: 'row' };
  if (tag === 'td') return { role: 'cell' };
  if (tag === 'th') return { role: 'columnheader' };
  if (tag === 'input') {
    const type = (el.getAttribute('type') ?? 'text').toLowerCase();
    if (type === 'button' || type === 'submit' || type === 'reset') {
      return { role: 'button' };
    }
    if (type === 'checkbox') return { role: 'checkbox' };
    if (TEXT_INPUT_TYPES.has(type)) return { role: 'textbox' };
  }
  return { role: 'generic' };
}

function textName(value: string | null | undefined): string | undefined {
  const text = collapseWhitespace(value ?? '');
  return text === '' ? undefined : text;
}

function attrName(value: string | null): string | undefined {
  return value?.trim() ? collapseWhitespace(value) : undefined;
}

function resolveName(el: Element, role: SnapshotRole): string | undefined {
  const aria = attrName(el.getAttribute('aria-label'));
  if (aria !== undefined) return aria;
  switch (role) {
    case 'heading':
    case 'link':
      return textName(el.textContent);
    case 'button': {
      const text = textName(el.textContent);
      if (text !== undefined) return text;
      return attrName(el.getAttribute('value'));
    }
    case 'textbox':
      return attrName(el.getAttribute('placeholder'));
    case 'combobox': {
      const selected = el.querySelector('option:checked');
      return textName(selected?.textContent);
    }
    case 'img':
      return attrName(el.getAttribute('alt'));
    default:
      return undefined;
  }
}

function collectAttrs(
  el: Element,
  role: SnapshotRole,
): Record<string, string> | undefined {
  const attrs: Record<string, string> = {};
  if (role === 'link') {
    const href = el.getAttribute('href');
    if (href) attrs.href = href;
  }
  if (role === 'textbox' || role === 'checkbox' || role === 'combobox') {
    const name = el.getAttribute('name');
    if (name) attrs.name = name;
  }
  return Object.keys(attrs).length > 0 ? attrs : undefined;
}

// Rows and cells (td and th alike) never get a Ref even when they carry an
// id or data-* attribute: they are structure, not targets, and a Ref is what
// feeds the page digest, where sample cell text must not land (ADR-0066).
function isNotable(el: Element, role: SnapshotRole): boolean {
  if (REF_ROLES.has(role)) return true;
  if (role === 'row' || role === 'cell' || role === 'columnheader') {
    return false;
  }
  if (el.id !== '') return true;
  for (const attr of Array.from(el.attributes)) {
    if (attr.name.startsWith('data-')) return true;
  }
  return false;
}

function isHidden(el: Element, allowFallback: boolean): boolean {
  if (typeof el.checkVisibility === 'function') {
    return !el.checkVisibility({ checkVisibilityCSS: true });
  }
  if (allowFallback) {
    const style = window.getComputedStyle(el);
    return (
      style.display === 'none' ||
      style.visibility === 'hidden' ||
      style.visibility === 'collapse'
    );
  }
  return false;
}

function walkElement(
  el: Element,
  depth: number,
  state: WalkState,
  ancestorName?: string,
): SnapshotNode | null {
  if (state.visited >= MAX_VISITED_NODES) {
    state.truncated = true;
    return null;
  }
  state.visited++;
  if (isHidden(el, depth <= 1)) return null;

  const { role, level } = mapRole(el);
  const name = resolveName(el, role);
  const attrs = collectAttrs(el, role);

  let ref: string | undefined;
  if (isNotable(el, role)) {
    const previous = elementRefs.get(el);
    const observed = signature(el);
    if (previous?.signature === observed) {
      ref = previous.ref;
    } else {
      ref = `e${nextRef++}`;
      elementRefs.set(el, { ref, signature: observed });
    }
    state.targets.set(ref, new WeakRef(el));
  }

  const children: SnapshotNode[] = [];
  // Carry the nearest named ancestor down the walk: a text run that is a
  // substring of that name is already represented by it (e.g. the runs
  // inside a named link or button, including ones wrapped in spans), so
  // emitting them again would duplicate content.
  const inheritedName = name ?? ancestorName;
  for (const child of Array.from(el.childNodes)) {
    if (state.truncated) break;
    if (child.nodeType === Node.ELEMENT_NODE) {
      const childEl = child as Element;
      if (SKIP_SUBTREE_TAGS.has(childEl.tagName)) continue;
      const childNode = walkElement(childEl, depth + 1, state, inheritedName);
      if (childNode) children.push(childNode);
    } else if (child.nodeType === Node.TEXT_NODE) {
      const run = collapseWhitespace(child.textContent ?? '');
      if (run === '') continue;
      if (inheritedName?.includes(run)) continue;
      children.push({ role: 'text', text: run, children: [] });
    }
  }

  return {
    role,
    children,
    ...(level !== undefined ? { level } : {}),
    ...(name !== undefined ? { name } : {}),
    ...(attrs !== undefined ? { attrs } : {}),
    ...(ref !== undefined ? { ref } : {}),
  };
}

function normalizeFilter(value: unknown): SnapshotFilter {
  return value === 'full' ? 'full' : 'interactive';
}

// canonicalHost is the host the control plane and the page agree on.
//
// The two sides reduce a url by different rules, so the string the control
// plane stored is not always the string the browser reports:
//
//   - the control plane trims a trailing dot ("example.com." is "example.com")
//     and drops the brackets of an IPv6 literal ("[::1]" is "::1"); the browser
//     keeps both;
//   - the control plane keeps an internationalized name as it was written
//     ("例え.テスト"), while the browser reports its punycode form.
//
// Comparing the raw strings therefore refuses a recall on a page that is
// exactly the page the strategy was learned on — a strategy that can never be
// executed and never says why. Both sides are put through the same reduction
// here, so the comparison is about the site and not about its spelling.
function canonicalHost(host: string): string {
  let h = host.trim().toLowerCase();
  if (h.startsWith('[') && h.endsWith(']')) {
    h = h.slice(1, -1);
  }
  if (h.endsWith('.')) {
    h = h.slice(0, -1);
  }
  if (hasNonASCII(h)) {
    // An internationalized name: the browser's own parser is the one that
    // knows the punycode form, so it is asked rather than guessed.
    try {
      h = new URL(`https://${h}`).hostname.toLowerCase();
      if (h.startsWith('[') && h.endsWith(']')) h = h.slice(1, -1);
      if (h.endsWith('.')) h = h.slice(0, -1);
    } catch {
      // A host the URL parser will not take is left as it is; the comparison
      // then fails, which is the safe direction.
    }
  }
  return h;
}

// hasNonASCII reports whether a string holds a character outside ASCII.
//
// It is written as a walk rather than a regular expression on purpose: a
// regex for "not ASCII" has to spell the control characters out, and the
// linter rightly objects to them being in one.
function hasNonASCII(value: string): boolean {
  for (const ch of value) {
    if ((ch.codePointAt(0) ?? 0) > 127) return true;
  }
  return false;
}

// canonicalPath is the path the control plane and the page agree on.
//
// The control plane stores the path as Go's URL parser escapes it, and Go
// escapes seven characters that the browser's URL parser leaves alone: an
// exclamation mark, an apostrophe, parentheses, an asterisk, a caret and a
// pipe. A path with one of them in it is the same path on both sides and a
// different string, so the comparison has to put the browser's form through
// the same escaping — otherwise the recall is refused on a page it belongs to.
const CONTROL_PLANE_EXTRA_ESCAPES = /[!'()*^|]/g;

function canonicalPath(path: string): string {
  return path.replace(
    CONTROL_PLANE_EXTRA_ESCAPES,
    (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`,
  );
}

function normalizeMaxChars(value: unknown, filter: SnapshotFilter): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0
    ? Math.floor(value)
    : defaultMaxCharsForFilter(filter);
}

function executeCommand(
  payload: DomCommand,
): DomCommandResult | Promise<WaitElementResult> {
  const { command, params } = payload;

  validateDocument(command, params);
  // A recalled strategy arrives with the conditions it must satisfy: the host
  // and path of the page view it was learned under, and the landmark mask that
  // view had. The check happens here, before anything is read, so a strategy
  // that does not apply to this page costs a refusal rather than a wrong
  // answer — and the read stays scoped to the selector either way, so a
  // refusal never widens into a whole-page read (ADR-0055, ADR-0064).
  //
  // The page view is the host plus the path with the query and the fragment
  // dropped, which is why the comparison is against location.pathname and not
  // location.href: a changed query string is not a different view.
  if (params._recall === true) {
    if (
      !['snapshot', 'gettext', 'gethtml'].includes(command) ||
      params.expected !== undefined ||
      canonicalHost(String(params._scope_host ?? '')) !==
        canonicalHost(location.hostname) ||
      canonicalPath(String(params._scope_path ?? '')) !==
        canonicalPath(location.pathname) ||
      params._landmarks !== pageLandmarks()
    ) {
      throw new Error(
        'Recalled strategy does not apply to this page. Observe the page again.',
      );
    }
  }
  if (
    params.expected !== undefined &&
    (!params.selector || (command === 'scroll' && params.selector === 'page'))
  ) {
    throw new Error('Expected target semantics require an element selector.');
  }
  const target = () => {
    if (params._recall === true) {
      // Learned selectors are structural CSS. A miss must not fall back to
      // text, and it has to say what was missing rather than hand a null to
      // the caller: a null read is a crash the agent cannot interpret, and a
      // crash on the recall path reads as "the strategy failed" when the
      // truth is "the strategy does not apply here".
      let el: Element | null = null;
      try {
        el = querySelector(params.selector as string);
      } catch {
        el = null;
      }
      if (!el) {
        throw new Error(`Element not found: ${params.selector as string}`);
      }
      return el;
    }
    return resolveSelector(params.selector as string, params.expected);
  };
  const observation = (el: Element) => {
    if (params._observe !== true) return {};
    const selector = params.selector;
    let matched = false;
    if (typeof selector === 'string' && !selector.startsWith('@')) {
      try {
        matched = document.querySelector(selector) === el;
      } catch {
        /* text selector */
      }
    }
    return {
      _memory: {
        document: documentId,
        view: currentView(),
        landmarks: pageLandmarks(),
        url: location.href,
        matched,
      },
    };
  };
  switch (command) {
    case 'click': {
      const el = target();
      // Read the facts at response time: navigation commits asynchronously,
      // so an unchanged URL is not "the action failed", and an intact target
      // is not "the result is correct" (ADR-0067). The baseline is taken
      // immediately before acting, so an earlier URL change is not counted.
      const baseline = captureBaseline(el);
      (el as HTMLElement).click();
      return {
        clicked: params.selector as string,
        ...postActionFacts(el, baseline),
      };
    }

    case 'type': {
      const el = target();
      if (params.sensitiveApproved !== true && isSensitiveField(el)) {
        throw new Error(SENSITIVE_FIELD_RECHECK_ERROR);
      }
      const input = el as HTMLInputElement;
      // Facts are read at response time (ADR-0067); the URL baseline is
      // taken before acting so an earlier change is not counted.
      const urlBefore = location.href;
      input.focus();
      if (target() !== input)
        throw new Error('Target changed on focus. Take a fresh snapshot.');
      if (params.sensitiveApproved !== true && isSensitiveField(input)) {
        throw new Error(SENSITIVE_FIELD_RECHECK_ERROR);
      }
      input.value = params.text as string;
      // Our own write is the acknowledged change, reported by
      // value_read_back; the semantics baseline is taken after it so only
      // what page handlers change is reported as target_intact.
      const baseline = captureBaseline(input, urlBefore);
      input.dispatchEvent(new Event('input', { bubbles: true }));
      input.dispatchEvent(new Event('change', { bubbles: true }));
      if (params.submit === true && input.form) {
        if (target() !== input)
          throw new Error(
            'Target changed before submit. Take a fresh snapshot.',
          );
        input.form.requestSubmit();
      }
      return {
        typed: params.text as string,
        ...postActionFacts(input, baseline),
        value_read_back: input.value === (params.text as string),
      };
    }

    case 'select': {
      const el = target();
      const select = el as HTMLSelectElement;
      const urlBefore = location.href;
      select.value = params.value as string;
      // The selected option's text feeds a combobox's semantics name, so the
      // baseline is taken after our own write: the selection we just made is
      // the acknowledged change, not the target changing meaning.
      const baseline = captureBaseline(select, urlBefore);
      select.dispatchEvent(new Event('change', { bubbles: true }));
      return {
        selected: params.value as string,
        ...postActionFacts(select, baseline),
        value_read_back: select.value === (params.value as string),
      };
    }

    case 'scroll': {
      if (params.selector === 'page' || !params.selector) {
        window.scrollBy(params.x as number, params.y as number);
      } else {
        const el = target();
        el.scrollBy(params.x as number, params.y as number);
      }
      return { scrolled: true };
    }

    case 'hover': {
      const el = target();
      el.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
      el.dispatchEvent(new MouseEvent('mouseenter', { bubbles: true }));
      return { hovered: params.selector as string };
    }

    case 'gettext': {
      const el = target();
      // innerText reflects rendering: block boxes and <br> become newlines,
      // and script/style/hidden subtrees are excluded. Fall back to a tag-
      // based walk for SVG/MathML and detached nodes.
      const text = el instanceof HTMLElement ? el.innerText : extractText(el);
      return {
        ...observation(el),
        text: text.trim() === '' ? null : text.trim(),
      };
    }

    case 'gethtml': {
      const el = target();
      return { ...observation(el), html: el.innerHTML };
    }

    case 'snapshot': {
      // One shape, always: the observation. The context mode that used to
      // live here belonged to ADR-0061's auto snapshot, which ADR-0064
      // superseded — the control plane no longer asks for it, so the
      // branch would only look like a live path.
      const selector = params.selector as string | undefined;
      const rootEl = selector ? target() : document.body;
      const filter = normalizeFilter(params.filter);
      const state: WalkState = {
        visited: 0,
        targets: new Map(),
        truncated: false,
      };
      const tree = walkElement(rootEl, 0, state) ?? {
        role: 'generic' as SnapshotRole,
        children: [],
      };
      const result = renderSnapshotTree(
        tree,
        normalizeMaxChars(params.max_chars, filter),
        { title: document.title, url: location.href },
        filter,
        state.truncated,
      );
      snapshotTargets = state.targets;
      return {
        ...result,
        ...observation(rootEl),
        documentId,
        truncated: result.truncated || state.truncated,
      };
    }

    case 'wait:element': {
      const selector = params.selector as string;
      const timeout = (params.timeout as number) || 10000;

      if (selector.startsWith('@')) {
        target();
        return { found: true, selector };
      }
      const tryResolve = (): Element | null => {
        try {
          return target();
        } catch {
          return null;
        }
      };

      if (tryResolve()) {
        return { found: true, selector };
      }

      return new Promise<WaitElementResult>((resolve, reject) => {
        const timer = setTimeout(() => {
          observer.disconnect();
          reject(
            new Error(`Element not found within ${timeout}ms: ${selector}`),
          );
        }, timeout);

        const observer = new MutationObserver(() => {
          if (tryResolve()) {
            clearTimeout(timer);
            observer.disconnect();
            resolve({ found: true, selector });
          }
        });

        observer.observe(document.body, { childList: true, subtree: true });
      });
    }

    default:
      throw new Error(`Unknown DOM command: ${command}`);
  }
}

chrome.runtime.onMessage.addListener((request, _sender, sendResponse) => {
  if (request.type === 'ping') {
    sendResponse({ type: 'pong' });
    return true;
  }

  if (request.type === 'command') {
    const payload = request.payload as DomCommand;
    Promise.resolve()
      .then(() => executeCommand(payload))
      .then((data) => sendResponse({ status: 'ok', data }))
      .catch((err) =>
        sendResponse({
          status: 'error',
          // Send the bare error code on the wire. `String(err)` would prefix
          // `Error: ` and break `err.message === SENSITIVE_FIELD_RECHECK_ERROR`
          // matching in background.ts (recheck-rejection path was dead code).
          error: err instanceof Error ? err.message : String(err),
        }),
      );
    return true;
  }

  if (request.type === 'preflight') {
    const selector = request.selector as string;
    Promise.resolve()
      .then(() => {
        validateDocument('type', request);
        const el = resolveSelector(selector, request.expected);
        return { sensitive: isSensitiveField(el) };
      })
      .then((data) => sendResponse({ status: 'ok', data }))
      .catch((err) =>
        sendResponse({
          status: 'error',
          error: err instanceof Error ? err.message : String(err),
        }),
      );
    return true;
  }

  return false;
});
