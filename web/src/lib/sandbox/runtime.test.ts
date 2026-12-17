// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import type { WidgetHost } from '../widgets/contract';
import { INIT_TYPE, type InitData } from './protocol';
import { Window as HappyWindow } from 'happy-dom';
import { runFrame, startRuntime, type RuntimeEnv } from './runtime';

/** The test widget: records the properties it gets. */
class FrameProbe extends HTMLElement {
  static last: FrameProbe | null = null;
  props: Record<string, unknown> = {};
  connectedCallback() {
    FrameProbe.last = this;
  }
}
for (const key of ['config', 'bound', 'size', 'formFactor', 'readOnly', 'host']) {
  Object.defineProperty(FrameProbe.prototype, key, {
    set(this: FrameProbe, v: unknown) {
      this.props[key] = v;
    },
    get(this: FrameProbe) {
      return this.props[key];
    }
  });
}
customElements.define('x-frame-probe', FrameProbe);

const ports: MessagePort[] = [];
afterEach(() => {
  for (const p of ports.splice(0)) p.close();
  document.body.replaceChildren();
  document.documentElement.removeAttribute('style');
  FrameProbe.last = null;
});

const env = (over: Partial<RuntimeEnv> = {}): RuntimeEnv => ({
  importModule: vi.fn(async () => {}),
  whenDefined: (el) => customElements.whenDefined(el),
  timeoutMs: 200,
  ...over
});

function init(over: Partial<InitData> = {}): InitData {
  return {
    type: INIT_TYPE,
    kind: 'widget',
    script: 'widget.js',
    element: 'x-frame-probe',
    lang: 'en',
    theme: { vars: { '--color-bg': '#101010' }, scheme: 'dark' },
    ...over
  };
}

/** Runs a frame; the test plays the platform on the other end of the port. */
function start(data: InitData, e: RuntimeEnv = env()) {
  const ch = new MessageChannel();
  ports.push(ch.port1, ch.port2);
  const requests: { id: number; op: string; args: Record<string, unknown> }[] = [];
  ch.port1.onmessage = (ev) => requests.push(ev.data);
  runFrame(window, data, ch.port2, e);
  const push = (p: string, d: unknown) => ch.port1.postMessage({ push: p, data: d });
  const answer = (id: number, result: unknown) => ch.port1.postMessage({ id, ok: true, result });
  return { requests, push, answer, port: ch.port1 };
}

const capA = { cap: { id: 'a', type: 'camera' }, device: { id: 'd' } };
const props = (over: Record<string, unknown> = {}) => ({
  config: { title: 'x' },
  bound: [capA],
  size: { w: 2, h: 1 },
  formFactor: 'desktop',
  readOnly: false,
  ...over
});

test('runtime sets props on element', async () => {
  const e = env();
  const { push, requests } = start(init(), e);
  push('props', props());
  await vi.waitFor(() => expect(FrameProbe.last).not.toBeNull());
  expect(e.importModule).toHaveBeenCalledWith(new URL('assets/widget.js', document.baseURI).href);
  const el = FrameProbe.last!;
  expect(el.props.config).toEqual({ title: 'x' });
  expect(el.props.size).toEqual({ w: 2, h: 1 });
  expect(el.props.formFactor).toBe('desktop');
  expect(el.props.readOnly).toBe(false);
  expect(typeof (el.props.host as WidgetHost).command).toBe('function');
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));

  // Every props push is set again.
  push('props', props({ readOnly: true, size: { w: 4, h: 2 } }));
  await vi.waitFor(() => expect(el.props.readOnly).toBe(true));
  expect(el.props.size).toEqual({ w: 4, h: 2 });
});

test('runtime host.stream returns null', async () => {
  const { push, requests, answer } = start(init());
  push('props', props());
  await vi.waitFor(() => expect(FrameProbe.last).not.toBeNull());
  const host = FrameProbe.last!.props.host as WidgetHost;
  expect(host.stream('a')).toBeNull();
  expect(host.snapshotUrl('a')).toBe(new URL('snapshot/a', document.baseURI).href);
  expect(host.locale).toBe('en');

  // state() from the pushed states; subscribers hear every push.
  const seen: string[] = [];
  host.subscribe(['a'], (id, s) => seen.push(`${id}:${JSON.stringify(s)}`));
  push('state', { capId: 'a', state: { availability: 'available' } });
  await vi.waitFor(() => expect(seen).toEqual(['a:{"availability":"available"}']));
  expect(host.state('a')).toEqual({ availability: 'available' });

  // Unbound capabilities are refused in the frame already.
  expect(() => host.state('b')).toThrow('not_allowed');
  await expect(host.command('b', 'turn_on')).rejects.toThrow('not_allowed');

  // Commands go over the port.
  const done = host.command('a', 'turn_on', { x: 1 });
  await vi.waitFor(() => expect(requests.find((r) => r.op === 'command')).toBeTruthy());
  const req = requests.find((r) => r.op === 'command')!;
  expect(req.args).toEqual({ capId: 'a', name: 'turn_on', args: { x: 1 } });
  answer(req.id, null);
  await expect(done).resolves.toBeUndefined();
});

test('runtime applies theme vars', async () => {
  const { push } = start(init());
  const root = document.documentElement;
  expect(root.style.getPropertyValue('--color-bg')).toBe('#101010');
  expect(root.lang).toBe('en');
  // "font-family: inherit" in a page resolves to the platform's font.
  expect(root.style.fontFamily).toContain('--font-family');
  push('theme', { vars: { '--color-bg': '#fafafa', 'color': 'red', '--x;y': '1' }, scheme: 'light', lang: 'de' });
  await vi.waitFor(() => expect(root.style.getPropertyValue('--color-bg')).toBe('#fafafa'));
  expect(root.lang).toBe('de');
  // Only custom properties with plain names are set.
  expect(root.style.getPropertyValue('color')).toBe('');
});

test('runtime refuses a script outside the assets and reports a missing element', async () => {
  const e = env();
  const bad = start(init({ script: '../../api/v1/me.js' }), e);
  await vi.waitFor(() => expect(bad.requests.map((r) => r.op)).toEqual(['error']));
  expect(e.importModule).not.toHaveBeenCalled();

  const late = start(init({ element: 'x-never-defined' }));
  await vi.waitFor(() => expect(late.requests).toEqual([expect.objectContaining({ op: 'error', args: { message: 'element not defined' } })]));
});

test('runtime takes only the parent window init with a port', () => {
  const add = vi.spyOn(window, 'addEventListener');
  startRuntime(window, env());
  const onInit = add.mock.calls.find((c) => c[0] === 'message')![1] as (ev: MessageEvent) => void;
  add.mockRestore();
  const remove = vi.spyOn(window, 'removeEventListener');
  // Without a port, or of another type: ignored, still waiting.
  onInit(new MessageEvent('message', { data: init(), source: window.parent }));
  onInit(new MessageEvent('message', { data: { ...init(), type: 'other' }, source: window.parent, ports: [new MessageChannel().port1] }));
  expect(remove).not.toHaveBeenCalled();
  remove.mockRestore();
});

/** A widget whose config setter throws once told to. */
class BrokenProbe extends HTMLElement {
  static breakNext = false;
  set config(_v: unknown) {
    if (BrokenProbe.breakNext) throw new Error('config rejected');
  }
}
customElements.define('x-broken-probe', BrokenProbe);

test('runtime reports a widget that throws on a later props push', async () => {
  const { push, requests } = start(init({ element: 'x-broken-probe' }));
  push('props', props());
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));
  BrokenProbe.breakNext = true;
  push('props', props({ config: { a: 2 } }));
  await vi.waitFor(() => expect(requests.find((r) => r.op === 'error')?.args).toEqual({ message: 'config rejected' }));
  BrokenProbe.breakNext = false;
});

test('runtime reports uncaught errors of the frame once', async () => {
  const { push, requests } = start(init());
  push('props', props());
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));
  window.dispatchEvent(new ErrorEvent('error', { message: 'boom' }));
  const rejection = new Event('unhandledrejection') as Event & { reason?: unknown };
  rejection.reason = new Error('later');
  window.dispatchEvent(rejection);
  await vi.waitFor(() => expect(requests.filter((r) => r.op === 'error')).toHaveLength(1));
  await new Promise((r) => setTimeout(r, 20));
  expect(requests.filter((r) => r.op === 'error')).toEqual([expect.objectContaining({ args: { message: 'boom' } })]);
});

test('runtime defines window.smarthome before a page module is evaluated', async () => {
  // The only page test of this file: the bridge cannot be redefined once set.
  const w = window as Window & { smarthome?: { pluginAction?: unknown } };
  let seenAtImport: unknown = 'not imported';
  const e = env({
    importModule: vi.fn(async () => {
      seenAtImport = w.smarthome?.pluginAction;
      customElements.define('x-page-probe', class extends HTMLElement {});
    })
  });
  const { requests } = start(init({ kind: 'page', script: 'page.js', element: 'x-page-probe' }), e);
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));
  expect(typeof seenAtImport).toBe('function');
});

test('runtime page t() returns the plugin text, also while the module is evaluated', async () => {
  // Needs its own window: window.smarthome is defined once and cannot be replaced.
  const win = new HappyWindow({ url: 'http://localhost/sandbox/tok/frame.html' }) as any;
  const w = win as unknown as { smarthome?: { t(k: string): string } };
  const atImport: string[] = [];
  const e = env({
    importModule: vi.fn(async () => {
      atImport.push(w.smarthome!.t('a'), w.smarthome!.t('only.de'), w.smarthome!.t('missing'), w.smarthome!.t('toString'));
      win.customElements.define('x-page-t', class extends (win.HTMLElement as typeof HTMLElement) {});
    }),
    whenDefined: (el) => win.customElements.whenDefined(el)
  });
  const ch = new MessageChannel();
  ports.push(ch.port1, ch.port2);
  const requests: { op: string }[] = [];
  ch.port1.onmessage = (ev) => requests.push(ev.data);
  runFrame(
    win,
    init({
      kind: 'page',
      script: 'page.js',
      element: 'x-page-t',
      lang: 'en',
      messages: { de: { a: 'A de', 'only.de': 'Nur de' }, en: { a: 'A en' } }
    }),
    ch.port2,
    e
  );
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));
  // Current language, then German, else the key (inherited names are no keys).
  expect(atImport).toEqual(['A en', 'Nur de', 'missing', 'toString']);
  ch.port1.postMessage({ push: 'theme', data: { vars: {}, scheme: 'dark', lang: 'de' } });
  await vi.waitFor(() => expect(w.smarthome!.t('a')).toBe('A de'));
  ch.port1.postMessage({ push: 'theme', data: { vars: {}, scheme: 'dark', lang: 'fr' } });
  await vi.waitFor(() => expect(w.smarthome!.t('a')).toBe('A de'));
});

test('runtime page openExternal sends the url with the gesture flag and limits the rate', async () => {
  const win = new HappyWindow({ url: 'http://localhost/sandbox/tok/frame.html' }) as any;
  let active = true;
  Object.defineProperty(win.navigator, 'userActivation', { get: () => ({ isActive: active }) });
  const w = win as unknown as { smarthome?: { openExternal(u: string): Promise<unknown> } };
  const e = env({
    importModule: vi.fn(async () => {
      win.customElements.define('x-page-ext', class extends (win.HTMLElement as typeof HTMLElement) {});
    }),
    whenDefined: (el) => win.customElements.whenDefined(el)
  });
  const ch = new MessageChannel();
  ports.push(ch.port1, ch.port2);
  const requests: { id: number; op: string; args: Record<string, unknown> }[] = [];
  ch.port1.onmessage = (ev) => requests.push(ev.data);
  runFrame(win, init({ kind: 'page', script: 'page.js', element: 'x-page-ext' }), ch.port2, e);
  await vi.waitFor(() => expect(requests.map((r) => r.op)).toContain('ready'));

  const done = w.smarthome!.openExternal('https://accounts.spotify.com/x');
  await vi.waitFor(() => expect(requests.find((r) => r.op === 'openExternal')).toBeTruthy());
  const req = requests.find((r) => r.op === 'openExternal')!;
  expect(req.args).toEqual({ url: 'https://accounts.spotify.com/x', gesture: true });
  ch.port1.postMessage({ id: req.id, ok: true, result: { opened: true } });
  await expect(done).resolves.toEqual({ opened: true });

  // A second call right away is refused in the frame; nothing is sent.
  await expect(w.smarthome!.openExternal('https://accounts.spotify.com/y')).rejects.toThrow('rate_limited');
  // Without a user activation nothing is sent either.
  active = false;
  await new Promise((r) => setTimeout(r, 1100));
  await expect(w.smarthome!.openExternal('https://accounts.spotify.com/z')).rejects.toThrow('gesture_required');
  expect(requests.filter((r) => r.op === 'openExternal')).toHaveLength(1);
});

test('runtime rejects with an Error that carries a valid code', async () => {
  const { push, requests, port } = start(init());
  push('props', props());
  await vi.waitFor(() => expect(FrameProbe.last).not.toBeNull());
  const host = FrameProbe.last!.props.host as WidgetHost;
  const cases: [unknown, string | undefined][] = [
    ['plugin_login_failed', 'plugin_login_failed'],
    [undefined, undefined],
    ['Bad Code', undefined],
    [42, undefined],
    ['a'.repeat(65), undefined]
  ];
  for (const [code, expected] of cases) {
    const before = requests.filter((r) => r.op === 'command').length;
    const p = host.command('a', 'turn_on');
    await vi.waitFor(() => expect(requests.filter((r) => r.op === 'command').length).toBe(before + 1));
    const req = requests.filter((r) => r.op === 'command').at(-1)!;
    port.postMessage({ id: req.id, ok: false, error: 'the plugin refused the request', code });
    const err = await p.catch((e) => e);
    expect(err).toBeInstanceOf(Error);
    expect(err.message).toBe('the plugin refused the request');
    if (expected === undefined) expect(err).not.toHaveProperty('code');
    else expect(err.code).toBe(expected);
  }
});
