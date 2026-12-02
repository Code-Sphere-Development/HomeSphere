// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { render, waitFor } from '@testing-library/svelte';
import type { WidgetHost } from '$lib/widgets/contract';
import { writable } from 'svelte/store';
import { createHost } from '$lib/widgets/host';
import { INIT_TYPE, MAX_RATE } from '$lib/sandbox/protocol';
import SandboxFrame from './SandboxFrame.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$lib/api', async (orig) => ({
  ...(await orig<typeof import('$lib/api')>()),
  // Tokens for the frame; plugin actions answer {result}.
  request: vi.fn(async (_method: string, path: string) =>
    path === '/sandbox/tokens'
      ? { token: 'tok', base_url: '/sandbox/tok/', expires_at: new Date(Date.now() + 3_600_000).toISOString() }
      : { result: 'done' }
  )
}));

const openPorts: MessagePort[] = [];
afterEach(() => {
  for (const p of openPorts.splice(0)) p.close();
  vi.useRealTimers();
  vi.clearAllMocks();
});

/**
 * Renders into a detached element: the test DOM cannot load the frame's
 * page, so the iframe is never connected; its load is played by the test.
 */
function renderDetached(props: Record<string, unknown>) {
  const target = document.createElement('div');
  render(SandboxFrame, { target, props: props as never });
  return { container: target };
}

const host = {
  state: vi.fn(() => ({ availability: 'available' })),
  subscribe: vi.fn(() => () => {}),
  command: vi.fn(async () => {}),
  history: vi.fn(async () => []),
  snapshotUrl: vi.fn(() => '/x'),
  stream: vi.fn(() => null),
  openDetails: vi.fn(),
  t: (k: string) => k,
  locale: 'de'
} as unknown as WidgetHost;

const widgetProps = {
  config: {},
  bound: [{ cap: { id: 'a' }, device: { id: 'd' } }],
  size: { w: 2, h: 1 },
  formFactor: 'desktop',
  readOnly: false
} as never;

test('SandboxFrame sets sandbox=allow-scripts without allow-same-origin', async () => {
  const api = await import('$lib/api');
  const onError = vi.fn();
  const { container } = renderDetached({
    kind: 'widget',
    origin: 'package:probe',
    script: 'widget.js',
    element: 'x-probe-widget',
    widgetType: 'x-probe',
    capabilityIds: ['a'],
    widgetProps,
    host,
    onError
  });
  const frame = await waitFor(() => {
    const f = container.querySelector('iframe');
    expect(f).not.toBeNull();
    return f!;
  });
  expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
  expect(frame.getAttribute('sandbox')).not.toContain('allow-same-origin');
  expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer');
  expect(frame.getAttribute('src')).toBe('/sandbox/tok/frame.html');
  expect(api.request).toHaveBeenCalledWith('POST', '/sandbox/tokens', {
    kind: 'widget',
    origin: 'package:probe',
    widget_type: 'x-probe',
    capability_ids: ['a']
  });

  // On load the port goes to exactly this frame's window, with the init data.
  const post = vi.fn();
  Object.defineProperty(frame, 'contentWindow', { value: { postMessage: post } });
  frame.dispatchEvent(new Event('load'));
  expect(post).toHaveBeenCalledTimes(1);
  const [msg, target, transfer] = post.mock.calls[0] as unknown as [Record<string, unknown>, string, MessagePort[]];
  expect(msg).toMatchObject({ type: INIT_TYPE, kind: 'widget', script: 'widget.js', element: 'x-probe-widget' });
  expect(target).toBe('*');
  expect(transfer).toHaveLength(1);
  // (The port of the channel: not compared by class, Node's and the DOM's differ.)
  expect(typeof transfer[0].postMessage).toBe('function');
  // The bound capabilities' states are forwarded.
  expect(host.subscribe).toHaveBeenCalledWith(['a'], expect.any(Function));

  // A second load (the frame navigated itself) gets no port.
  frame.dispatchEvent(new Event('load'));
  expect(post).toHaveBeenCalledTimes(1);
  expect(onError).toHaveBeenCalledWith('frame navigated');
  transfer[0].close();
});

test('SandboxFrame asks a page token for its plugin page', async () => {
  const api = await import('$lib/api');
  const { container } = renderDetached({
    kind: 'page',
    origin: 'plugin:shop',
    page: 'main',
    script: 'ui/page.js',
    element: 'shop-page',
    onError: vi.fn()
  });
  await waitFor(() => expect(container.querySelector('iframe')).not.toBeNull());
  expect(api.request).toHaveBeenCalledWith('POST', '/sandbox/tokens', { kind: 'page', origin: 'plugin:shop', page: 'main' });
});

test('SandboxFrame gives a page only the bounded, string-only catalog in its init message', async () => {
  const { container } = renderDetached({
    kind: 'page',
    origin: 'plugin:shop',
    page: 'main',
    script: 'ui/page.js',
    element: 'shop-page',
    messages: { de: { a: 'A', bad: 5 }, en: { huge: 'x'.repeat(70_000) }, fr: { a: 'F' } },
    onError: vi.fn()
  });
  const frame = await waitFor(() => {
    const f = container.querySelector('iframe');
    expect(f).not.toBeNull();
    return f!;
  });
  const post = vi.fn();
  Object.defineProperty(frame, 'contentWindow', { value: { postMessage: post } });
  frame.dispatchEvent(new Event('load'));
  const [msg, , transfer] = post.mock.calls[0] as unknown as [Record<string, unknown>, string, MessagePort[]];
  expect(msg.messages).toEqual({ de: { a: 'A' } });
  transfer[0].close();
});

/** Waits for the frame's (current) iframe other than `not`, plays its load and returns the frame's port. */
async function loadFrame(container: HTMLElement, not: HTMLIFrameElement | null = null) {
  const frame = await waitFor(() => {
    const f = container.querySelector('iframe');
    expect(f).not.toBeNull();
    expect(f).not.toBe(not);
    return f!;
  });
  const post = vi.fn();
  Object.defineProperty(frame, 'contentWindow', { value: { postMessage: post } });
  frame.dispatchEvent(new Event('load'));
  const port = (post.mock.calls[0] as unknown as [unknown, string, MessagePort[]])[2][0];
  openPorts.push(port);
  const answers = new Map<number, unknown>();
  port.onmessage = (ev) => {
    if (typeof ev.data?.id === 'number') answers.set(ev.data.id, ev.data);
  };
  let next = 1;
  /** Sends a request as the frame would and waits for its answer. */
  const call = async (op: string, args: Record<string, unknown>) => {
    const id = next++;
    port.postMessage({ id, op, args });
    return waitFor(() => {
      expect(answers.has(id)).toBe(true);
      return answers.get(id);
    });
  };
  return { frame, port, call };
}

test('SandboxFrame page actions go to its own plugin only', async () => {
  const api = await import('$lib/api');
  const nav = await import('$app/navigation');
  const { container } = renderDetached({ kind: 'page', origin: 'plugin:shop', page: 'main', script: 'ui/page.js', element: 'shop-page', onError: vi.fn() });
  const { call } = await loadFrame(container);

  expect(await call('pluginAction', { plugin: 'other', action: 'wipe' })).toEqual({ id: 1, ok: false, error: 'not_allowed' });
  expect(api.request).not.toHaveBeenCalledWith('POST', expect.stringContaining('/plugins/'), expect.anything());

  expect(await call('pluginAction', { plugin: 'shop', action: 'scan', payload: { a: 1 } })).toEqual({ id: 2, ok: true, result: 'done' });
  expect(api.request).toHaveBeenCalledWith('POST', '/plugins/shop/actions/scan', { a: 1 });
  // Without a plugin ID the platform's own is used as well.
  await call('pluginAction', { action: 'list' });
  expect(api.request).toHaveBeenCalledWith('POST', '/plugins/shop/actions/list', {});

  expect(await call('navigate', { path: '/p/other/page' })).toEqual({ id: 4, ok: false, error: 'not_allowed' });
  expect(await call('navigate', { path: '/p/shop/../../admin' })).toEqual({ id: 5, ok: false, error: 'not_allowed' });
  expect(nav.goto).not.toHaveBeenCalled();
  expect(await call('navigate', { path: '/p/shop/other' })).toEqual({ id: 6, ok: true, result: null });
  expect(nav.goto).toHaveBeenCalledWith('/p/shop/other');
  // Widget ops are not offered to a page.
  expect(await call('command', { capId: 'a', name: 'turn_on' })).toEqual({ id: 7, ok: false, error: 'unsupported_op' });
});

test('SandboxFrame openExternal asks with the host name and opens with noopener only after confirmation', async () => {
  const open = vi.fn();
  vi.stubGlobal('open', open);
  const { container } = renderDetached({ kind: 'page', origin: 'plugin:shop', page: 'main', script: 'ui/page.js', element: 'shop-page', onError: vi.fn() });
  const { call } = await loadFrame(container);
  const url = 'https://accounts.spotify.com/authorize?client_id=1';
  const dialogOf = () =>
    waitFor(() => {
      const d = container.querySelector('[role="dialog"]');
      expect(d).not.toBeNull();
      return d!;
    });
  const press = (d: Element, label: string) => (Array.from(d.querySelectorAll('button')).find((b) => b.textContent === label) as HTMLButtonElement).click();

  // Refused before any dialog: not https, credentials, no gesture.
  expect(await call('openExternal', { url: 'http://accounts.spotify.com/', gesture: true })).toMatchObject({ ok: false, error: 'invalid_url' });
  expect(await call('openExternal', { url: 'https://u:p@accounts.spotify.com/', gesture: true })).toMatchObject({ ok: false, error: 'invalid_url' });
  expect(await call('openExternal', { url, gesture: false })).toMatchObject({ ok: false, error: 'gesture_required' });
  expect(container.querySelector('[role="dialog"]')).toBeNull();

  // Declined: nothing opens.
  let answer = call('openExternal', { url, gesture: true });
  let dialog = await dialogOf();
  expect(dialog.textContent).toContain('Externe Seite öffnen: accounts.spotify.com?');
  press(dialog, 'Abbrechen');
  expect(await answer).toMatchObject({ ok: true, result: { opened: false } });
  expect(open).not.toHaveBeenCalled();
  expect(container.querySelector('[role="dialog"]')).toBeNull();

  // Confirmed: opened in a new tab without access to the app.
  answer = call('openExternal', { url, gesture: true });
  dialog = await dialogOf();
  press(dialog, 'Öffnen');
  expect(await answer).toMatchObject({ ok: true, result: { opened: true } });
  expect(open).toHaveBeenCalledWith(url, '_blank', 'noopener,noreferrer');
});

test('SandboxFrame widgets cannot open external pages', async () => {
  const bound = [{ cap: { id: 'a', type: 'switch', level: 'control' }, device: { id: 'd' } }] as never;
  const { container } = renderDetached({
    kind: 'widget',
    origin: 'package:probe',
    script: 'widget.js',
    element: 'x-probe-widget',
    widgetType: 'x-probe',
    capabilityIds: ['a'],
    widgetProps: { config: {}, bound, size: { w: 1, h: 1 }, formFactor: 'desktop', readOnly: false },
    host,
    onError: vi.fn()
  });
  const { call } = await loadFrame(container);
  expect(await call('openExternal', { url: 'https://a.example/', gesture: true })).toMatchObject({ ok: false, error: 'unsupported_op' });
});

test('SandboxFrame widget commands go through the real host, which refuses unbound capabilities', async () => {
  const run = vi.fn(async () => 'sent' as const);
  const bound = [{ cap: { id: 'a', type: 'switch', level: 'control' }, device: { id: 'd' } }] as never;
  const realHost = createHost(bound, { states: writable(new Map()), state: () => undefined, run, openDetails: vi.fn() });
  const { container } = renderDetached({
    kind: 'widget',
    origin: 'package:probe',
    script: 'widget.js',
    element: 'x-probe-widget',
    widgetType: 'x-probe',
    capabilityIds: ['a'],
    widgetProps: { config: {}, bound, size: { w: 1, h: 1 }, formFactor: 'desktop', readOnly: false },
    host: realHost,
    onError: vi.fn()
  });
  const { call } = await loadFrame(container);
  expect(await call('command', { capId: 'b', name: 'turn_on' })).toEqual({ id: 1, ok: false, error: 'not_allowed' });
  expect(await call('history', { capId: 'b', range: '1h' })).toEqual({ id: 2, ok: false, error: 'not_allowed' });
  expect(run).not.toHaveBeenCalled();
  expect(await call('command', { capId: 'a', name: 'turn_on' })).toEqual({ id: 3, ok: true, result: null });
  expect(run).toHaveBeenCalledWith('a', 'turn_on', {});
  expect(await call('snapshotUrl', { capId: 'a' })).toEqual({ id: 4, ok: true, result: 'snapshot/a' });
  // Page ops are not offered to a widget.
  expect(await call('pluginAction', { action: 'x' })).toEqual({ id: 5, ok: false, error: 'unsupported_op' });
});

test('SandboxFrame reloads a flooding frame at most 3 times, then fails', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  const api = await import('$lib/api');
  const onError = vi.fn();
  const { container } = renderDetached({ kind: 'page', origin: 'plugin:shop', page: 'main', script: 'ui/page.js', element: 'shop-page', onError });
  let frame: HTMLIFrameElement | null = null;
  for (let reload = 0; reload <= 3; reload++) {
    const loaded = await loadFrame(container, frame);
    frame = loaded.frame;
    // Over the rate, second after second, until the bridge gives up on it.
    for (let s = 0; s <= 6; s++) {
      vi.setSystemTime(Date.now() + 1000);
      for (let i = 0; i < MAX_RATE + 5; i++) loaded.port.postMessage({ id: i + 1, op: 'ready', args: {} });
      await new Promise((r) => setTimeout(r, 15));
    }
  }
  await waitFor(() => expect(onError).toHaveBeenCalledWith('overload'));
  // The first token and three reloads: no fourth new token.
  expect(vi.mocked(api.request).mock.calls.filter((c) => c[1] === '/sandbox/tokens')).toHaveLength(4);
  expect(container.querySelector('iframe')).toBeNull();
});
