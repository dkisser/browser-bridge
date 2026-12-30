// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import {
  type FakeElement,
  fakeElement,
  openContentScript,
} from './helpers/content-script-env';

function pageWith(button: FakeElement, location: { href: string }) {
  return pageHolding('#save', button, location);
}

function pageHolding(
  selector: string,
  element: FakeElement,
  location: { href: string },
) {
  const body = { ...fakeElement('BODY'), childNodes: [element] };
  return {
    body,
    location,
    querySelector: (s: string) => (s === selector ? element : null),
  };
}

test('click reports the URL unchanged and the target intact at response time', async () => {
  const button = fakeElement('BUTTON', { textContent: 'Save' });
  const page = pageWith(button, { href: 'https://example.test/start' });
  const script = await openContentScript('plain', page);
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', {
      selector: '#save',
      documentId,
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports a URL change the click handler made synchronously', async () => {
  const location = { href: 'https://example.test/start' };
  const button = fakeElement('BUTTON', { textContent: 'Save' });
  button.click = () => {
    location.href = 'https://example.test/next';
  };
  const script = await openContentScript('url', pageWith(button, location));
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', {
      selector: '#save',
      documentId,
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: true,
        target_intact: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports the target as not intact when its semantics changed', async () => {
  const button = fakeElement('BUTTON', { textContent: 'Save' });
  button.click = () => {
    button.textContent = 'Saved';
  };
  const script = await openContentScript(
    'semantics',
    pageWith(button, { href: 'https://example.test/start' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', {
      selector: '#save',
      documentId,
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports the value read back and the target intact at response time', async () => {
  const input = fakeElement('INPUT');
  const script = await openContentScript(
    'type',
    pageHolding('#name', input, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', {
      selector: '#name',
      documentId,
      text: 'Ada',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'Ada',
        url_changed: false,
        target_intact: true,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports value_read_back false when the control did not keep the value', async () => {
  const input = fakeElement('INPUT');
  let stored = '';
  Object.defineProperty(input, 'value', {
    get: () => stored,
    set: (next: string) => {
      stored = next.slice(0, 3);
    },
  });
  const script = await openContentScript(
    'type-truncated',
    pageHolding('#name', input, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', {
      selector: '#name',
      documentId,
      text: 'AdaLovelace',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'AdaLovelace',
        url_changed: false,
        target_intact: true,
        value_read_back: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports the URL and target changes the page made in response', async () => {
  const location = { href: 'https://example.test/form' };
  const input = fakeElement('INPUT');
  input.dispatchEvent = (event) => {
    if (event.type === 'change') {
      location.href = 'https://example.test/done';
      input.setAttribute('placeholder', 'Saved');
    }
    return true;
  };
  const script = await openContentScript(
    'type-response',
    pageHolding('#name', input, location),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', {
      selector: '#name',
      documentId,
      text: 'Ada',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'Ada',
        url_changed: true,
        target_intact: false,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports the selected value read back and the target intact', async () => {
  const select = fakeElement('SELECT');
  const labels: Record<string, string> = { a: 'Alpha', b: 'Beta' };
  let chosen = 'a';
  Object.defineProperty(select, 'value', {
    get: () => chosen,
    set: (next: string) => {
      chosen = next in labels ? next : '';
    },
  });
  select.querySelector = (selector) =>
    selector === 'option:checked'
      ? fakeElement('OPTION', { textContent: labels[chosen] ?? '' })
      : null;
  const script = await openContentScript(
    'select',
    pageHolding('#status', select, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', {
      selector: '#status',
      documentId,
      value: 'b',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'b',
        url_changed: false,
        target_intact: true,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports value_read_back false when the control rejected the value', async () => {
  const select = fakeElement('SELECT');
  const labels: Record<string, string> = { a: 'Alpha', b: 'Beta' };
  let chosen = 'a';
  Object.defineProperty(select, 'value', {
    get: () => chosen,
    set: (next: string) => {
      chosen = next in labels ? next : '';
    },
  });
  select.querySelector = (selector) =>
    selector === 'option:checked'
      ? fakeElement('OPTION', { textContent: labels[chosen] ?? '' })
      : null;
  const script = await openContentScript(
    'select-rejected',
    pageHolding('#status', select, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', {
      selector: '#status',
      documentId,
      value: 'missing',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'missing',
        url_changed: false,
        target_intact: true,
        value_read_back: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports the URL and target changes the page made in response', async () => {
  const location = { href: 'https://example.test/form' };
  const select = fakeElement('SELECT');
  select.dispatchEvent = (event) => {
    if (event.type === 'change') {
      location.href = 'https://example.test/done';
      select.getRootNode = () => select;
    }
    return true;
  };
  const script = await openContentScript(
    'select-response',
    pageHolding('#status', select, location),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', {
      selector: '#status',
      documentId,
      value: 'b',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'b',
        url_changed: true,
        target_intact: false,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports the target as not intact when it left the document', async () => {
  const button = fakeElement('BUTTON', { textContent: 'Save' });
  button.click = () => {
    button.getRootNode = () => button;
  };
  const script = await openContentScript(
    'detached',
    pageWith(button, { href: 'https://example.test/start' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', {
      selector: '#save',
      documentId,
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: false,
      },
    });
  } finally {
    script.restore();
  }
});
