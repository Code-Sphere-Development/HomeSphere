// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { installBridge, markPluginPageLoaded, needsReloadAfterPlugin, pageScript, type PluginPage, type SmarthomeBridge } from './plugins';

const page = (over: Partial<PluginPage> = {}): PluginPage => ({
  id: 'control',
  title: { de: 'Steuerpult' },
  icon: '',
  element: 'sim-control-page',
  script_url: '/api/v1/plugins/sim/assets/ui/control.js',
  ...over
});

afterEach(() => vi.unstubAllGlobals());

test('plugin page scripts must be the plugin’s own assets and elements valid custom elements', () => {
  expect(pageScript('sim', page())).toBe('/api/v1/plugins/sim/assets/ui/control.js');
  expect(pageScript('other', page())).toBeNull();
  expect(pageScript('sim', page({ script_url: 'https://evil.example/x.js' }))).toBeNull();
  expect(pageScript('sim', page({ script_url: '/api/v1/plugins/sim/assets/../../auth/x.js' }))).toBeNull();
  expect(pageScript('sim', page({ script_url: '/api/v1/plugins/sim/assets/ui/x.css' }))).toBeNull();
  expect(pageScript('sim', page({ script_url: '/api/v1/plugins/sim/assets/%2e%2e/%2E%2E/auth/x.js' }))).toBeNull();
  expect(pageScript('sim', page({ script_url: '/api/v1/plugins/sim/assets/ui/%2Ex.js' }))).toBeNull();
  for (const bad of [
    '/api/v1/plugins/sim/assets/ui\\..\\x.js',
    '/api/v1/plugins/sim/assets/ui/\tx.js',
    '/api/v1/plugins/sim/assets/ui/x.js ',
    '/api/v1/plugins/sim/assets/ui/a%2Fb.js',
    'https://evil.example/api/v1/plugins/sim/assets/ui/x.js',
    '//evil.example/api/v1/plugins/sim/assets/ui/x.js',
    '/api/v1/plugins/sim/assets/ui/x.js?a=1',
    '/api/v1/plugins/sim/assets/ui/x.js#h'
  ]) {
    expect(pageScript('sim', page({ script_url: bad })), bad).toBeNull();
  }
  expect(pageScript('sim', page({ element: 'script' }))).toBeNull();
  expect(pageScript('sim', page({ element: 'img onerror=x' }))).toBeNull();
});

test('window.smarthome is frozen, not replaceable, and calls plugin actions', async () => {
  const fetchMock = vi.fn(async () => new Response(JSON.stringify({ result: { ok: 1 } }), { status: 200 }));
  vi.stubGlobal('fetch', fetchMock);
  const w = window as Window & { smarthome?: SmarthomeBridge };
  installBridge(w);
  const bridge = w.smarthome!;
  expect(Object.isFrozen(bridge)).toBe(true);
  expect(() => {
    (w as unknown as Record<string, unknown>).smarthome = {};
  }).toThrow();
  installBridge(w); // a second install changes nothing
  expect(w.smarthome).toBe(bridge);

  expect(await bridge.pluginAction('sim', 'list_devices', { a: 1 })).toEqual({ ok: 1 });
  const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
  expect(url).toBe('/api/v1/plugins/sim/actions/list_devices');
  expect(init.method).toBe('POST');
  expect(JSON.parse(init.body as string)).toEqual({ a: 1 });
  expect(bridge.t('common.cancel')).toBe('Abbrechen');
  expect(bridge.t('sim.unknown.key')).toBe('sim.unknown.key');
});

test('leaving a plugin page needs a full reload', () => {
  expect(needsReloadAfterPlugin('/devices')).toBe(false);
  markPluginPageLoaded('/p/sim/control');
  expect(needsReloadAfterPlugin('/p/sim/control')).toBe(false);
  expect(needsReloadAfterPlugin('/devices')).toBe(true);
  expect(needsReloadAfterPlugin('/p/other/page')).toBe(true);
});
