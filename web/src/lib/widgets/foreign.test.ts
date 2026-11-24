// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import { writable } from 'svelte/store';
import type { LayoutTab, Widget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import Grid from '$lib/components/dashboard/Grid.svelte';
import { mountCustomWidget, WIDGET_PROPS } from './adapter';
import type { WidgetHost, WidgetProps } from './contract';
import CustomWidget from './CustomWidget.svelte';
import { createHost } from './host';
import { foreignSpec, loadForeignWidget, widgetScript, type ForeignWidgetJSON, type LoaderEnv } from './loader';
import { createRegistry, getWidget, registry } from './registry';

function cap(id: string, over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: { on: false }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off', 'toggle'],
    ...over
  };
}

function dev(c: Capability): Device {
  return { id: c.device_id, name: `Gerät ${c.id}`, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
}

function layoutOf(widgets: Widget[]): LayoutTab {
  return { id: 'main', subheader: [], sections: [{ id: 's1', title: '', area_id: '', collapsible: false, widgets }] };
}

function pkg(over: Partial<ForeignWidgetJSON> = {}): ForeignWidgetJSON {
  return {
    type: 'x-probe',
    source: 'package',
    origin: 'probe',
    script_url: '/api/v1/widgets/probe/assets/widget.js',
    title: { de: 'Sonde', en: 'Probe' },
    icon: 'mdi:test-tube',
    element: 'x-probe-widget',
    sizes: { min: { w: 1, h: 1 }, max: { w: 4, h: 2 }, default: { phone: { w: 2, h: 1 }, tablet: { w: 2, h: 1 }, desktop: { w: 2, h: 1 } } },
    binding: 'capability',
    ...over
  };
}

/** The test widget: records what it received; its host is kept for the test to act through. */
class ProbeWidget extends HTMLElement {
  static instances: ProbeWidget[] = [];
  received: Record<string, unknown> = {};
  sets: string[] = [];
  connectedCallback() {
    ProbeWidget.instances.push(this);
  }
}
for (const key of WIDGET_PROPS) {
  Object.defineProperty(ProbeWidget.prototype, key, {
    set(this: ProbeWidget, v: unknown) {
      this.received[key] = v;
      this.sets.push(key);
    },
    get(this: ProbeWidget) {
      return this.received[key];
    }
  });
}
customElements.define('x-probe-widget', ProbeWidget);

const env = (over: Partial<LoaderEnv> = {}): LoaderEnv & { importScript: ReturnType<typeof vi.fn> } =>
  ({ importScript: vi.fn(async () => undefined), whenDefined: (e: string) => customElements.whenDefined(e), timeoutMs: 50, ...over }) as never;

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  locale.set('de');
  ProbeWidget.instances = [];
  fetchMock = vi.fn(
    async () => new Response(JSON.stringify({ pending: false, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => vi.unstubAllGlobals());

test('custom element widget gets the props and reaches only its bound capability (Review Focus 1)', async () => {
  await loadForeignWidget(pkg(), registry, env());
  expect(getWidget('x-probe')?.element).toBe('x-probe-widget');

  const mine = cap('mine');
  const other = cap('other');
  render(Grid, {
    tab: layoutOf([{ id: 'w1', type: 'x-probe', x: 0, y: 0, w: 2, h: 1, capability_id: 'mine', config: { label: 'Hallo' } }]),
    formFactor: 'phone',
    // The viewer may see both capabilities, but only "mine" is bound to the widget.
    devices: [dev(mine), dev(other)],
    dashboardId: 'dash'
  });
  await waitFor(() => expect(ProbeWidget.instances).toHaveLength(1));
  const el = ProbeWidget.instances[0];
  expect(el.received.config).toEqual({ label: 'Hallo' });
  expect(el.received.size).toEqual({ w: 2, h: 1 });
  expect(el.received.formFactor).toBe('phone');
  expect(el.received.readOnly).toBe(false);
  expect((el.received.bound as { cap: Capability }[]).map((b) => b.cap.id)).toEqual(['mine']);

  const host = el.received.host as WidgetHost;
  expect(host.state('mine')?.reported).toEqual({ on: false });

  // Another capability: refused, nothing sent, nothing revealed.
  await expect(host.command('other', 'turn_on')).rejects.toThrow('not_allowed');
  expect(() => host.state('other')).toThrow('not_allowed');
  expect(() => host.snapshotUrl('other')).toThrow('not_allowed');
  expect(fetchMock).not.toHaveBeenCalled();

  // The bound capability goes through the normal command path.
  await host.command('mine', 'turn_on');
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(String(fetchMock.mock.calls[0][0])).toContain('/capabilities/mine/command');
  expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({ name: 'turn_on' });
});

test('CustomWidget sets changed properties again, unchanged ones not', async () => {
  const c = cap('c1');
  const host = createHost([{ cap: c, device: dev(c) }], {
    states: writable(new Map<string, WsCapState>()),
    state: () => c.state,
    run: async () => 'sent',
    openDetails: () => {}
  });
  const props: WidgetProps & { element: string } = {
    element: 'x-probe-widget',
    config: { a: 1 },
    bound: [{ cap: c, device: dev(c) }],
    size: { w: 2, h: 1 },
    formFactor: 'desktop',
    readOnly: false,
    host
  };
  const { rerender, unmount } = render(CustomWidget, props);
  await tick();
  const el = ProbeWidget.instances[0];
  expect(el.sets.sort()).toEqual([...WIDGET_PROPS].sort());
  el.sets = [];
  await rerender({ config: { a: 2 }, readOnly: true });
  await tick();
  expect(el.received.config).toEqual({ a: 2 });
  expect(el.received.readOnly).toBe(true);
  expect(el.sets.sort()).toEqual(['config', 'readOnly']);
  expect(ProbeWidget.instances).toHaveLength(1); // the same element, not a new one
  unmount();
  expect(el.isConnected).toBe(false);
});

test('mountCustomWidget refuses undefined or invalid elements', () => {
  const target = document.createElement('div');
  const props = {} as WidgetProps;
  expect(() => mountCustomWidget(target, 'x-not-defined', props)).toThrow();
  expect(() => mountCustomWidget(target, 'script', props)).toThrow();
  expect(target.children).toHaveLength(0);
});

test('loader rejects cross-origin and foreign script URLs without importing them', async () => {
  const refused: Partial<ForeignWidgetJSON>[] = [
    { script_url: 'https://evil.example/api/v1/widgets/probe/assets/widget.js' },
    { script_url: '//evil.example/api/v1/widgets/probe/assets/widget.js' },
    { script_url: 'data:text/javascript,alert(1)' },
    { script_url: 'javascript:alert(1)' },
    { script_url: '/api/v1/widgets/other/assets/widget.js' }, // another package's file
    { script_url: '/api/v1/widgets/probe/assets/../../other/assets/widget.js' },
    { script_url: '/api/v1/widgets/probe/assets/%2e%2e/x.js' },
    { script_url: '/api/v1/widgets/probe/assets/widget.js?x=1' },
    { script_url: '/api/v1/widgets/probe/assets/widget.json' },
    { script_url: '/api/v1/plugins/probe/assets/widget.js' }, // a package script from plugin assets
    { type: 'x-other' }, // type and origin do not match
    { element: 'div' },
    { source: 'plugin', type: 'p-sim-scene', origin: 'sim', script_url: '/api/v1/plugins/hue/assets/ui/scene.js' }
  ];
  for (const over of refused) {
    const e = env();
    const r = createRegistry();
    expect(widgetScript(pkg(over))).toBeNull();
    await expect(loadForeignWidget(pkg(over), r, e)).rejects.toThrow('widget_refused');
    expect(e.importScript).not.toHaveBeenCalled();
    expect(r.getWidget(pkg(over).type)).toBeUndefined();
  }
  // Accepted: same-origin files of exactly that plugin or package.
  expect(widgetScript(pkg())).toBe('/api/v1/widgets/probe/assets/widget.js');
  expect(
    widgetScript(pkg({ source: 'plugin', type: 'p-sim-scene', origin: 'sim', script_url: '/api/v1/plugins/sim/assets/ui/scene.js' }))
  ).toBe('/api/v1/plugins/sim/assets/ui/scene.js');
});

test('loader registers only after the element is defined, and never over a built-in', async () => {
  const r = createRegistry();
  const e = env();
  await expect(loadForeignWidget(pkg({ type: 'x-late', origin: 'late', script_url: '/api/v1/widgets/late/assets/w.js', element: 'x-late-widget' }), r, e)).rejects.toThrow(
    'element not defined'
  );
  expect(e.importScript).toHaveBeenCalledWith('/api/v1/widgets/late/assets/w.js');
  expect(r.getWidget('x-late')).toBeUndefined();

  await loadForeignWidget(pkg(), r, e);
  const w = r.getWidget('x-probe');
  expect(w?.element).toBe('x-probe-widget');
  expect(w?.spec).toEqual(foreignSpec(pkg()));
  expect(w?.spec.title.en).toBe('Probe');

  const builtin = { ...foreignSpec(pkg()), type: 'tile' };
  r.registerBuiltin(builtin, CustomWidget as never);
  expect(r.registerForeign({ ...builtin }, 'x-probe-widget', CustomWidget as never)).toBe(false);
  expect(r.getWidget('tile')?.element).toBeUndefined();
});

test('host.locale follows the language', () => {
  const c = cap('c1');
  const host = createHost([{ cap: c, device: dev(c) }], {
    states: writable(new Map<string, WsCapState>()),
    state: () => c.state,
    run: async () => 'sent',
    openDetails: () => {}
  });
  expect(host.locale).toBe('de');
  locale.set('en');
  expect(host.locale).toBe('en');
});

test('loader picks SandboxFrame for sandboxed widgets', async () => {
  const api = await import('$lib/api');
  const request = vi.spyOn(api, 'request').mockResolvedValue({
    token: 'tok',
    base_url: '/sandbox/tok/',
    expires_at: new Date(Date.now() + 3_600_000).toISOString()
  });
  const r = createRegistry();
  const e = env();
  const w = pkg({ type: 'x-boxed', origin: 'boxed', script_url: '/api/v1/widgets/boxed/assets/ui/w.js', element: 'x-boxed-widget', sandboxed: true });
  await loadForeignWidget(w, r, e);
  // Nothing of it runs in the app's origin: registered without importing.
  expect(e.importScript).not.toHaveBeenCalled();
  const entry = r.getWidget('x-boxed');
  expect(entry?.sandbox).toEqual({ origin: 'package:boxed', script: 'ui/w.js', widgetType: 'x-boxed' });
  // Refused script URLs stay refused when sandboxed.
  await expect(loadForeignWidget({ ...w, type: 'x-evil', origin: 'evil', script_url: 'https://evil.example/w.js' }, r, e)).rejects.toThrow('widget_refused');

  // The widget renders as a sandbox frame (detached: the test DOM loads no frame page).
  const c = cap('c1');
  const target = document.createElement('div');
  render(CustomWidget, {
    target,
    props: {
      element: entry!.element!,
      sandbox: entry!.sandbox,
      config: {},
      bound: [{ cap: c, device: dev(c) }],
      size: { w: 2, h: 1 },
      formFactor: 'desktop',
      readOnly: false,
      host: createHost([{ cap: c, device: dev(c) }], { states: writable(new Map()), state: () => c.state, run: async () => 'sent', openDetails: () => {} })
    }
  });
  await waitFor(() => expect(target.querySelector('iframe')?.getAttribute('sandbox')).toBe('allow-scripts'));
  expect(target.querySelector('x-boxed-widget')).toBeNull();
  expect(request).toHaveBeenCalledWith('POST', '/sandbox/tokens', { kind: 'widget', origin: 'package:boxed', widget_type: 'x-boxed', capability_ids: ['c1'] });
  request.mockRestore();
});
