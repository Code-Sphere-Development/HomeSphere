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

test('the bridge resolves the open plugin\'s own keys first, then the core\'s', async () => {
  const { loadPluginTranslations, createBridge } = await import('./plugins');
  const { locale } = await import('./i18n');
  locale.set('de');
  const files: Record<string, unknown> = {
    '/api/v1/plugins/sim/assets/i18n/de.json': { 'sim.control.title': 'Simulator-Steuerpult', 'sim.only_de': 'Nur deutsch' },
    '/api/v1/plugins/sim/assets/i18n/en.json': { 'sim.control.title': 'Simulator control', 'sim.only_en': 'English only' }
  };
  const fetcher = (async (url: string) =>
    files[url] ? new Response(JSON.stringify(files[url]), { status: 200 }) : new Response('', { status: 404 })) as unknown as typeof fetch;
  const plugin = { plugin_id: 'sim', name: { de: 'Simulator' }, pages: [], actions: [], translations_url: '/api/v1/plugins/sim/assets/i18n' };
  await loadPluginTranslations(plugin, fetcher);
  const bridge = createBridge();
  expect(bridge.t('sim.control.title')).toBe('Simulator-Steuerpult');
  expect(bridge.t('sim.only_en')).toBe('English only'); // falls back to another language of the plugin
  expect(bridge.t('common.cancel')).toBe('Abbrechen'); // then the core
  expect(bridge.t('sim.unknown')).toBe('sim.unknown');
  locale.set('en');
  expect(bridge.t('sim.control.title')).toBe('Simulator control');
  locale.set('de');

  // A URL outside the plugin's own assets is not fetched; the catalog is empty again.
  await loadPluginTranslations({ ...plugin, translations_url: '/api/v1/plugins/other/assets/i18n' }, fetcher);
  expect(bridge.t('sim.control.title')).toBe('sim.control.title');
});

test('fetchPluginCatalog returns the plugin\'s files by language, strings only, and nothing for foreign URLs', async () => {
  const { fetchPluginCatalog } = await import('./plugins');
  const fetcher = (async (url: string) =>
    url === '/api/v1/plugins/sim/assets/i18n/de.json'
      ? new Response(JSON.stringify({ a: 'A', n: 5 }), { status: 200 })
      : new Response('', { status: 404 })) as unknown as typeof fetch;
  const plugin = { plugin_id: 'sim', name: { de: 'Simulator' }, pages: [], actions: [], translations_url: '/api/v1/plugins/sim/assets/i18n' };
  expect(await fetchPluginCatalog(plugin, fetcher)).toEqual({ de: { a: 'A' } });
  expect(await fetchPluginCatalog({ ...plugin, translations_url: '/api/v1/plugins/other/assets/i18n' }, fetcher)).toEqual({});
});
