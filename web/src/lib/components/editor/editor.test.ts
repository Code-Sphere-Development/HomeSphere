// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { Dashboard } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { LayoutV2 } from '$lib/layout';
import '$lib/widgets/builtin';
import { foreignWidgetsState, loadForeignWidgets } from '$lib/widgets/loader';
import { getWidget, registry } from '$lib/widgets/registry';
import { get } from 'svelte/store';
import { EditorDrafts } from './drafts.svelte';
import EditMode from './EditMode.svelte';
import { brokenReason, contentHeight, keyEdit, limitsOf, moveSection, addSection, moveChip, tabIdFor, viewChrome } from './ops';
import { paletteEntries, searchPalette, suggestWidgetType } from './palette';

vi.mock('$app/navigation', () => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));

function cap(id: string, display_type = 'switch', over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type: display_type,
    display_type,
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

function dev(c: Capability, name: string, over: Partial<Device> = {}): Device {
  return { id: c.device_id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c], ...over };
}

const layoutOf = (widgets: LayoutV2['sections'][number]['widgets']): LayoutV2 => ({
  version: 2,
  fit: false,
  sections: [{ id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets }]
});

const dashboard: Dashboard = {
  id: 'dash1',
  slug: 'mein',
  title: 'Mein Dashboard',
  icon: '',
  nav_icon: null,
  show_in_sidebar: true,
  position: 1,
  template: null,
  created_at: ''
};

const json = (body: unknown, status = 200) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

type Call = { method: string; url: string; body: unknown };
let calls: Call[];
let routes: Record<string, (c: Call) => Response>;

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  calls = [];
  routes = {};
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const c: Call = { method: init?.method ?? 'GET', url, body: init?.body ? JSON.parse(String(init.body)) : undefined };
      calls.push(c);
      const path = url.replace(/^\/api\/v1/, '').split('?')[0];
      const h = routes[`${c.method} ${path}`];
      return h ? h(c) : json({ error: { code: 'not_found' } }, 404);
    })
  );
});

afterEach(() => vi.unstubAllGlobals());

/** What the core answers: layout version 3, the v2 test layouts as its single tab "main". */
const asV3 = (l: LayoutV2) => ({ version: 3, fit: l.fit, tabs: [{ id: 'main', subheader: [], sections: l.sections }] });

/** The edited first tab of a stored (version 3) layout as a v2 layout. */
const firstTabOf = (put: unknown): LayoutV2 => {
  const l = (put as { layout: { fit: boolean; tabs: { sections: LayoutV2['sections'] }[] } }).layout;
  return { version: 2, fit: l.fit, sections: l.tabs[0].sections };
};

function serveDashboard(layoutFor: Partial<Record<string, { layout: LayoutV2; revision: number; inherited_from: string | null }>>) {
  routes['GET /dashboards/mein'] = (c) => {
    const ff = new URL(c.url, 'http://x').searchParams.get('form_factor') ?? 'desktop';
    const v = layoutFor[ff] ?? { layout: { version: 2, fit: false, sections: [] }, revision: 0, inherited_from: null };
    return json({ dashboard, tabs: [{ id: 'main', title: '', icon: '' }], ...v, layout: asV3(v.layout) });
  };
  routes['GET /admin/areas'] = () => json({ areas: [{ id: 'a1', name: 'Küche', position: 1 }] });
}

// --- undo / editor state ---------------------------------------------------

test('drafts: undo/redo per form factor, unsaved changes survive switching the form factor', async () => {
  serveDashboard({
    desktop: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 3, inherited_from: null },
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 0, inherited_from: 'desktop' }
  });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  expect(d.dirty()).toBe(false);
  const moved = keyEdit(d.layout!, 'w1', 'ArrowRight', false, 12, limitsOf(getWidget('tile')?.spec))!;
  d.apply(moved);
  expect(d.dirty()).toBe(true);
  expect(d.canUndo).toBe(true);
  d.undo();
  expect(d.layout!.sections[0].widgets[0].x).toBe(0);
  expect(d.dirty()).toBe(false);
  d.redo();
  expect(d.layout!.sections[0].widgets[0].x).toBe(1);

  await d.select('phone');
  expect(d.editable).toBe(false); // inherited: read-only until an own layout is created
  expect(d.draft()!.inheritedFrom).toBe('desktop');
  await d.select('desktop');
  expect(d.layout!.sections[0].widgets[0].x).toBe(1); // still there
  expect(d.anyDirty).toBe(true);
});

test('drafts: an own layout created from the inherited one is the reflowed copy and gets saved', async () => {
  serveDashboard({
    phone: {
      layout: layoutOf([
        { id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' },
        { id: 'w2', type: 'tile', x: 2, y: 0, w: 2, h: 1, capability_id: 'b' }
      ]),
      revision: 0,
      inherited_from: 'desktop'
    }
  });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 1 });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('phone');
  d.createOwn();
  expect(d.editable).toBe(true);
  expect(d.dirty()).toBe(true);
  expect(d.layout!.sections[0].widgets.map((w) => [w.x, w.y, w.w])).toEqual([
    [0, 0, 2],
    [2, 0, 2]
  ]);
  expect(await d.save()).toBe('saved');
  const put = calls.find((c) => c.method === 'PUT')!;
  expect(put.body).toMatchObject({ revision: 0, layout: { version: 3, tabs: [{ id: 'main', subheader: [] }] } });
  expect(d.dirty()).toBe(false);
  expect(d.draft()!.revision).toBe(1);
});

test('drafts edit the first tab; other tabs and every subheader are saved unchanged', async () => {
  const og = { id: 'og', subheader: [{ id: 'i2', type: 'info_health' }], sections: [{ id: 's2', title: 'OG', area_id: '', collapsible: false, widgets: [{ id: 'w2', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'b' }] }] };
  const main = { id: 'main', subheader: [{ id: 'i1', type: 'info_count', config: { display_type: 'light' } }], sections: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]).sections };
  routes['GET /dashboards/mein'] = () =>
    json({ dashboard, tabs: [{ id: 'main', title: 'EG', icon: '' }, { id: 'og', title: 'OG', icon: '' }], layout: { version: 3, fit: false, tabs: [main, og] }, revision: 2, inherited_from: null });
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () => json({ revision: 3 });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  expect(d.layout!.sections.map((s) => s.id)).toEqual(['s1']);
  d.apply(keyEdit(d.layout!, 'w1', 'ArrowRight', false, 12, limitsOf(undefined))!);
  expect(await d.save()).toBe('saved');
  const put = calls.find((c) => c.method === 'PUT')!.body as { layout: { version: number; tabs: typeof main[] } };
  expect(put.layout.version).toBe(3);
  expect(put.layout.tabs.map((t) => t.id)).toEqual(['main', 'og']);
  expect(put.layout.tabs[0].subheader).toEqual(main.subheader);
  expect(put.layout.tabs[0].sections[0].widgets[0].x).toBe(1);
  expect(put.layout.tabs[1]).toEqual(og);
});

test('save sends the loaded revision; a 409 is a conflict and nothing is marked saved', async () => {
  serveDashboard({
    desktop: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 7, inherited_from: null }
  });
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () =>
    json({ error: { code: 'layout_conflict', message: 'stale revision' } }, 409);
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.apply(keyEdit(d.layout!, 'w1', 'ArrowDown', false, 12, limitsOf(undefined))!);
  expect(await d.save()).toBe('conflict');
  const put = calls.find((c) => c.method === 'PUT')!;
  expect((put.body as { revision: number }).revision).toBe(7);
  expect(d.draft()!.conflict).toBe(true);
  expect(d.dirty()).toBe(true);
});

test('save: a refused layout shows the reason', async () => {
  serveDashboard({
    desktop: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 1, inherited_from: null }
  });
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () =>
    json({ error: { code: 'unknown_ref', message: 'widget w1: unknown capability "a"' } }, 400);
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.apply(keyEdit(d.layout!, 'w1', 'ArrowRight', false, 12, limitsOf(undefined))!);
  expect(await d.save()).toBe('error');
  expect(d.draft()!.error).toContain('nicht mehr gibt');
  expect(d.draft()!.error).toContain('unknown capability');
});

test('save that stops part-way still reports what was stored (the view must reload)', async () => {
  const own = (rev: number) => ({
    layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]),
    revision: rev,
    inherited_from: null
  });
  serveDashboard({ desktop: own(3), phone: own(5) });
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () => json({ revision: 4 });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ error: { code: 'unknown_ref', message: 'x' } }, 400);
  const d = new EditorDrafts('dash1', 'mein');
  expect(d.storedAny).toBe(false);
  await d.select('phone');
  d.apply(keyEdit(d.layout!, 'w1', 'ArrowRight', false, 4, limitsOf(undefined))!);
  await d.select('desktop');
  d.apply(keyEdit(d.layout!, 'w1', 'ArrowRight', false, 12, limitsOf(undefined))!);
  expect(await d.save()).toBe('error');
  expect(d.ff).toBe('phone');
  expect(d.dirty('desktop')).toBe(false);
  expect(d.storedAny).toBe(true);
});

test('edit mode: closing after a partial save tells the view to reload', async () => {
  const a = cap('a');
  const own = (rev: number) => ({
    layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]),
    revision: rev,
    inherited_from: null
  });
  serveDashboard({ desktop: own(3), phone: own(5) });
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () => json({ revision: 4 });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ error: { code: 'unknown_ref', message: 'x' } }, 400);
  const { container, onclose } = renderEditor([dev(a, 'Lampe')]);
  await fireEvent.keyDown(await tileOf(container, 'w1'), { key: 'ArrowRight' });
  await fireEvent.click(screen.getByRole('button', { name: /^Desktop/ }));
  await waitFor(() => expect(screen.getByRole('button', { name: /^Desktop/ }).getAttribute('aria-pressed')).toBe('true'));
  await fireEvent.keyDown(await tileOf(container, 'w1'), { key: 'ArrowRight' });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PUT').length).toBe(2));
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Verwerfen' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true, undefined)); // discarded: no tab to return to
});

test('removing an own layout deletes it on the server and inherits again', async () => {
  let deleted = false;
  serveDashboard({});
  routes['GET /dashboards/mein'] = () =>
    json({
      dashboard,
      tabs: [{ id: 'main', title: '', icon: '' }],
      layout: asV3(layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }])),
      revision: deleted ? 0 : 2,
      inherited_from: deleted ? 'tablet' : null
    });
  routes['DELETE /admin/dashboards/dash1/layouts/phone'] = () => {
    deleted = true;
    return new Response(null, { status: 204 });
  };
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('phone');
  expect(d.editable).toBe(true);
  await d.removeOwn();
  expect(deleted).toBe(true);
  expect(d.editable).toBe(false);
  expect(d.draft()!.inheritedFrom).toBe('tablet');
});

// --- pure ops ----------------------------------------------------------------

test('keyboard: arrows move via the engine (pushing others down), Shift+arrows resize within the type limits', () => {
  const l = layoutOf([
    { id: 'a', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'x' },
    { id: 'b', type: 'tile', x: 2, y: 0, w: 2, h: 1, capability_id: 'y' }
  ]);
  const tile = limitsOf(getWidget('tile')?.spec);
  const moved = keyEdit(l, 'a', 'ArrowRight', false, 4, tile)!;
  const byId = (x: LayoutV2, id: string) => x.sections[0].widgets.find((w) => w.id === id)!;
  expect([byId(moved, 'a').x, byId(moved, 'a').y]).toEqual([1, 0]);
  expect(byId(moved, 'b').y).toBe(1); // pushed below
  const wider = keyEdit(l, 'a', 'ArrowDown', true, 4, tile)!;
  expect([byId(wider, 'a').w, byId(wider, 'a').h]).toEqual([2, 2]);
  // tile max is 4×4, the grid has 4 columns: no wider than that
  let big = l;
  for (let i = 0; i < 6; i++) big = keyEdit(big, 'a', 'ArrowRight', true, 4, tile)!;
  expect(byId(big, 'a').w).toBe(4);
  expect(keyEdit(l, 'a', 'x', false, 4, tile)).toBeNull();
  expect(keyEdit(l, 'missing', 'ArrowRight', false, 4, tile)).toBeNull();
});

test('sections can be added and reordered', () => {
  const { layout, id } = addSection(layoutOf([]), 'Neu');
  expect(layout.sections.map((s) => s.id)).toEqual(['s1', id]);
  expect(moveSection(layout, id, -1).sections.map((s) => s.id)).toEqual([id, 's1']);
  expect(moveSection(layout, id, 1)).toBe(layout); // already last
});

test('broken tiles: a foreign type is "loading" while foreign widgets load', () => {
  const w = { id: 'w', type: 'p-sim-scene', w: 1, h: 1 };
  expect(brokenReason(w, undefined, [], null, true)).toBe('loading');
  expect(brokenReason({ ...w, type: 'x-pkg' }, undefined, [], null, true)).toBe('loading');
  expect(brokenReason(w, undefined, [], null, false)).toBe('unknown_type');
  expect(brokenReason({ ...w, type: 'nope' }, undefined, [], null, true)).toBe('unknown_type');
});

test('broken tiles: unknown type and references that no longer exist', () => {
  const a = cap('a');
  const devices = [dev(a, 'Lampe')];
  const areas = new Set(['a1']);
  const spec = (type: string) => getWidget(type)?.spec;
  expect(brokenReason({ id: 'w', type: 'tile', w: 1, h: 1, capability_id: 'a' }, spec('tile'), devices, areas)).toBeNull();
  expect(brokenReason({ id: 'w', type: 'tile', w: 1, h: 1, capability_id: 'gone' }, spec('tile'), devices, areas)).toBe('unknown_ref');
  expect(brokenReason({ id: 'w', type: 'nope', w: 1, h: 1 }, spec('nope'), devices, areas)).toBe('unknown_type');
  expect(brokenReason({ id: 'w', type: 'area', w: 2, h: 2, area_id: 'old' }, spec('area'), devices, areas)).toBe('unknown_ref');
  expect(brokenReason({ id: 'w', type: 'clock', w: 1, h: 1 }, spec('clock'), devices, areas)).toBeNull();
});

test('content height for the fit warning counts rows, gaps and headings', () => {
  const l = layoutOf([{ id: 'a', type: 'tile', x: 0, y: 0, w: 2, h: 3 }]);
  expect(contentHeight(l, 4, 100, 10, 30, 20)).toBe(3 * 100 + 2 * 10 + 30);
  // Two half sections share a row: the taller one counts, no gap between them.
  const side: LayoutV2 = {
    version: 2,
    fit: false,
    sections: [
      { id: 'a', title: 'A', area_id: '', collapsible: false, w: 6, widgets: [{ id: 'x', type: 'tile', x: 0, y: 0, w: 2, h: 2 }] },
      { id: 'b', title: '', area_id: '', collapsible: false, w: 6, widgets: [{ id: 'y', type: 'tile', x: 0, y: 0, w: 2, h: 1 }] },
      { id: 'c', title: '', area_id: '', collapsible: false, widgets: [{ id: 'z', type: 'tile', x: 0, y: 0, w: 2, h: 1 }] }
    ]
  };
  expect(contentHeight(side, 12, 100, 10, 30, 20)).toBe(2 * 100 + 10 + 30 + 20 + 100);
  expect(contentHeight(side, 4, 100, 10, 30, 20)).toBe(2 * 100 + 10 + 30 + 20 + 100 + 20 + 100); // phone: one per row
});

test('the fit warning adds the view chrome: page around the grid, tab bar with several tabs, subheader with chips', () => {
  const page = { top: 80, bottom: 16 };
  expect(viewChrome(page, 60, 50, 1, 0)).toBe(96);
  expect(viewChrome(page, 60, 50, 2, 0)).toBe(156);
  expect(viewChrome(page, 60, 50, 1, 3)).toBe(146);
  expect(viewChrome(page, 60, 50, 3, 1)).toBe(206);
});

// --- palette -------------------------------------------------------------------

test('palette suggests the widget type of the display type: light → light, others → tile', () => {
  expect(suggestWidgetType('light')).toBe('light');
  expect(suggestWidgetType('temperature')).toBe('value');
  expect(suggestWidgetType('switch')).toBe('tile');
});

test('palette lists capabilities, groups, areas and widget types sorted by name and searches them', () => {
  const lamp = cap('l', 'light', { name: 'Decke' });
  const group = dev(cap('g', 'light'), 'Alle Lichter', { is_group: true });
  const entries = paletteEntries([dev(lamp, 'Wohnzimmerlampe'), group], [{ id: 'a1', name: 'Küche', position: 1 }]);
  const labels = entries.map((e) => e.label);
  expect(labels).toEqual([...labels].sort((x, y) => x.localeCompare(y, 'de')));
  const light = entries.find((e) => e.key === 'c:l')!;
  expect(light.suggested).toBe('light');
  expect(light.types[0]).toBe('light');
  expect(light.types).toContain('tile');
  expect(entries.find((e) => e.key === 'g:d-g')?.suggested).toBe('group');
  expect(entries.find((e) => e.key === 'a:a1')?.suggested).toBe('area');
  expect(entries.some((e) => e.key === 'w:clock')).toBe(true);
  expect(searchPalette(entries, 'wohnzimmer decke').map((e) => e.key)).toEqual(['c:l']);
  expect(searchPalette(entries, 'küche').map((e) => e.key)).toEqual(['a:a1']);
});

test('the grid palette never offers info chips (zone subheader); they are registered for the subheader', () => {
  const temp = cap('t', 'temperature', { type: 'sensor' });
  const entries = paletteEntries([dev(temp, 'Thermometer')], []);
  const types = entries.flatMap((e) => e.types);
  expect(types.some((x) => x.startsWith('info_'))).toBe(false);
  expect(registry.listWidgets().some((w) => w.spec.zone === 'subheader')).toBe(false);
  expect(registry.listWidgets({ displayType: 'temperature' }).some((w) => w.spec.type === 'info_value')).toBe(false);
  expect(registry.listWidgets({ zone: 'subheader' }).map((w) => w.spec.type).sort()).toEqual([
    'info_average',
    'info_calendar',
    'info_calendar_select',
    'info_count',
    'info_energy',
    'info_health',
    'info_power',
    'info_tasks',
    'info_timer',
    'info_value',
    'info_weather',
    'lights_off'
  ]);
});

test('palette names sort naturally: "Zimmer 2" before "Zimmer 10"', () => {
  const rooms = [
    { id: 'z10', name: 'Zimmer 10', position: 0 },
    { id: 'z2', name: 'Zimmer 2', position: 1 }
  ];
  expect(paletteEntries([], rooms).filter((e) => e.kind === 'area').map((e) => e.label)).toEqual(['Zimmer 2', 'Zimmer 10']);
});

// --- edit mode component -------------------------------------------------------

function renderEditor(devices: Device[], over: Partial<Dashboard> = {}) {
  const onclose = vi.fn();
  const r = render(EditMode, { dashboard: { ...dashboard, ...over }, devices, formFactor: 'phone', onclose });
  return { ...r, onclose };
}

async function tileOf(container: HTMLElement, id: string): Promise<HTMLElement> {
  return waitFor(() => {
    const el = container.querySelector<HTMLElement>(`[data-edit-tile="${id}"]`);
    if (!el) throw new Error(`tile ${id} not rendered`);
    return el;
  });
}

const gridArea = (el: Element | null) => (el as HTMLElement | null)?.style.gridArea.replace(/\s+/g, ' ');

test('edit mode: keyboard moves and resizes the focused tile and announces it', async () => {
  const a = cap('a');
  serveDashboard({
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 1, inherited_from: null }
  });
  const { container } = renderEditor([dev(a, 'Lampe')]);
  const tile = await tileOf(container, 'w1');
  expect(gridArea(tile)).toBe('1 / 1 / span 1 / span 2');
  tile.focus();
  await fireEvent.keyDown(tile, { key: 'ArrowRight' });
  await waitFor(() => expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 2 / span 1 / span 2'));
  await waitFor(() => expect(container.textContent).toContain('verschoben nach Spalte 2, Zeile 1'));
  await fireEvent.keyDown(container.querySelector('[data-edit-tile="w1"]')!, { key: 'ArrowDown', shiftKey: true });
  await waitFor(() => expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 2 / span 2 / span 2'));
  expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(false);

  await fireEvent.keyDown(container.querySelector('[data-edit-tile="w1"]')!, { key: 'Enter' });
  const settings = await screen.findByRole('dialog'); // the settings modal
  await fireEvent.keyDown(settings, { key: 'Escape' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.keyDown(container.querySelector('[data-edit-tile="w1"]')!, { key: 'Delete' });
  await waitFor(() => expect(container.querySelector('[data-edit-tile="w1"]')).toBeNull());
});

test('edit mode: a save conflict shows the message with a reload option', async () => {
  const a = cap('a');
  serveDashboard({
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 4, inherited_from: null }
  });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ error: { code: 'layout_conflict' } }, 409);
  const { container } = renderEditor([dev(a, 'Lampe')]);
  const tile = await tileOf(container, 'w1');
  await fireEvent.keyDown(tile, { key: 'ArrowRight' });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(await screen.findByText('Jemand anderes hat dieses Dashboard geändert – neu laden?')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Neu laden' }));
  await waitFor(() => expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 2'));
  expect(screen.queryByText('Jemand anderes hat dieses Dashboard geändert – neu laden?')).toBeNull();
});

test('edit mode: a broken tile is marked and can be removed', async () => {
  serveDashboard({
    phone: {
      layout: layoutOf([
        { id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'deleted' },
        { id: 'w2', type: 'x-unknown', x: 2, y: 0, w: 2, h: 1 }
      ]),
      revision: 1,
      inherited_from: null
    }
  });
  const { container } = renderEditor([]);
  await screen.findByText('Das verknüpfte Gerät, die Fähigkeit oder der Raum existiert nicht mehr.');
  expect(screen.getByText('Unbekannter Widget-Typ „x-unknown“.')).toBeTruthy();
  const remove = screen.getAllByRole('button', { name: /^„.*“ entfernen$/ });
  await fireEvent.click(remove[0]);
  await waitFor(() => expect(container.querySelector('[data-edit-tile="w1"]')).toBeNull());
});

test('edit mode: foreign widgets still loading are not broken and are saved unchanged', async () => {
  const a = cap('a');
  const foreign = { id: 'w2', type: 'x-late', x: 2, y: 0, w: 2, h: 1, config: { city: 'Köln' } };
  serveDashboard({
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }, foreign]), revision: 2, inherited_from: null }
  });
  let answer!: (r: Response) => void;
  routes['GET /widgets'] = () => new Promise<Response>((r) => (answer = r)) as unknown as Response;
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 3 });
  const loaded = loadForeignWidgets();
  expect(get(foreignWidgetsState)).toBe('loading');

  const { container } = renderEditor([dev(a, 'Lampe')]);
  await screen.findByText('Widget „x-late“ wird geladen …');
  expect(screen.queryByText('Unbekannter Widget-Typ „x-late“.')).toBeNull();
  expect(container.querySelector('[data-edit-tile="w2"]')?.classList.contains('broken')).toBe(false);

  // Saving now keeps the foreign tile as it is.
  await fireEvent.keyDown(await tileOf(container, 'w1'), { key: 'ArrowDown' });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = { layout: firstTabOf(calls.find((c) => c.method === 'PUT')!.body) };
  expect(put.layout.sections[0].widgets.find((w) => w.id === 'w2')).toMatchObject(foreign);

  // Loaded, and the type does not exist: now it is broken.
  answer(json({ widgets: [] }));
  await loaded;
  expect(get(foreignWidgetsState)).toBe('done');
  await screen.findByText('Unbekannter Widget-Typ „x-late“.');
});

test('edit mode: an inherited layout is read-only until an own layout is created', async () => {
  const a = cap('a');
  serveDashboard({
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 6, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 0, inherited_from: 'desktop' }
  });
  const { container } = renderEditor([dev(a, 'Lampe')]);
  await screen.findByText('Erbt von Desktop');
  const tile = container.querySelector<HTMLElement>('[data-edit-tile="w1"]')!;
  expect(tile.tabIndex).toBe(-1);
  expect(gridArea(tile)).toBe('1 / 1 / span 1 / span 2'); // derived 12 → 4
  await fireEvent.click(screen.getByRole('button', { name: 'Eigenes Layout anlegen' }));
  await waitFor(() => expect(container.querySelector<HTMLElement>('[data-edit-tile="w1"]')!.tabIndex).toBe(0));
  expect(screen.getByRole('button', { name: 'Eigenes Layout entfernen' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Eigenes Layout anlegen' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(false);
});

test('edit mode: adding a light from the palette uses the suggested light widget', async () => {
  const lamp = cap('l', 'light', { name: 'Decke', commands: ['turn_on', 'turn_off'] });
  serveDashboard({ phone: { layout: layoutOf([]), revision: 1, inherited_from: null } });
  const { container } = renderEditor([dev(lamp, 'Wohnzimmerlampe')]);
  await fireEvent.click((await screen.findAllByRole('button', { name: 'Widget hinzufügen' }))[0]);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'decke' } });
  await fireEvent.click(screen.getByRole('option', { name: /^Wohnzimmerlampe/ }));
  // the suggested type is preselected (the first of the looks)
  expect((screen.getByRole('radio', { name: /^Licht/ }) as HTMLInputElement).checked).toBe(true);
  await fireEvent.click(screen.getByRole('button', { name: 'Hinzufügen' }));
  await waitFor(() => expect(container.querySelector('[data-edit-tile]')).not.toBeNull());
  const tile = container.querySelector<HTMLElement>('[data-edit-tile]')!;
  expect(tile.getAttribute('aria-label')).toContain('Licht: Wohnzimmerlampe: Decke');
});

test('edit mode: a standard dashboard is not editable and points to the Verwaltung', async () => {
  serveDashboard({});
  renderEditor([], { template: 'lighting' });
  expect((await screen.findByRole('link', { name: 'Dashboards' })).getAttribute('href')).toBe('/admin/dashboards');
  expect(screen.queryByRole('button', { name: 'Speichern' })).toBeNull();
});

test('edit mode: the toolbar has no template export', async () => {
  serveDashboard({
    phone: { layout: layoutOf([]), revision: 1, inherited_from: null }
  });
  const { container } = renderEditor([]);
  await screen.findByRole('button', { name: 'Speichern' });
  expect(screen.queryByText('Als Vorlage exportieren')).toBeNull();
  expect(container.querySelector('a[download]')).toBeNull();
});

test('edit mode: in-app navigation with unsaved changes is held and asked for', async () => {
  const nav = await import('$app/navigation');
  const a = cap('a');
  serveDashboard({
    phone: { layout: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]), revision: 1, inherited_from: null }
  });
  vi.mocked(nav.beforeNavigate).mockClear();
  const { container } = renderEditor([dev(a, 'Lampe')]);
  const guard = vi.mocked(nav.beforeNavigate).mock.calls.at(-1)![0];
  const navigation = (type: string) => ({
    type,
    willUnload: type === 'leave',
    to: { url: new URL('http://x/devices') },
    cancel: vi.fn()
  });

  const clean = navigation('link');
  guard(clean as never);
  expect(clean.cancel).not.toHaveBeenCalled();

  await fireEvent.keyDown(await tileOf(container, 'w1'), { key: 'ArrowRight' });
  const leave = navigation('leave');
  guard(leave as never);
  expect(leave.cancel).toHaveBeenCalled(); // the browser asks (beforeunload)
  expect(screen.queryByRole('dialog')).toBeNull();

  const link = navigation('link');
  guard(link as never);
  expect(link.cancel).toHaveBeenCalled();
  const dialog = await screen.findByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verlassen' }));
  await waitFor(() => expect(nav.goto).toHaveBeenCalledWith(link.to.url));
});

test('edit mode: widget settings open as a modal; cancel drops, "Übernehmen" applies as one edit', async () => {
  const layout: LayoutV2 = {
    version: 2,
    fit: false,
    sections: [
      { id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets: [{ id: 'w1', type: 'text', x: 0, y: 0, w: 2, h: 1, config: { text: 'Hallo' } }] },
      { id: 's2', title: 'Küche', area_id: '', collapsible: false, widgets: [] }
    ]
  };
  serveDashboard({ phone: { layout, revision: 1, inherited_from: null } });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 2 });
  const { container } = renderEditor([]);
  await tileOf(container, 'w1');
  const open = () => fireEvent.click(screen.getAllByRole('button', { name: /^Einstellungen von/ })[0]);

  // Cancel (Escape) with a typed change: nothing applied.
  await open();
  let dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Text'), { target: { value: 'Geändert' } });
  await fireEvent.keyDown(dialog, { key: 'Escape' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(true);

  // Apply: text and section in one step.
  await open();
  dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Text'), { target: { value: 'Neu' } });
  await fireEvent.change(within(dialog).getByLabelText('Abschnitt'), { target: { value: 's2' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Übernehmen' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = { layout: firstTabOf(calls.find((c) => c.method === 'PUT')!.body) };
  expect(put.layout.sections[0].widgets).toEqual([]);
  expect(put.layout.sections[1].widgets[0]).toMatchObject({ id: 'w1', config: { text: 'Neu' } });
});

test('widget settings modal: a click beside it cancels (a drag out of it does not), focus returns to the tile', async () => {
  serveDashboard({ phone: { layout: layoutOf([{ id: 'w1', type: 'text', x: 0, y: 0, w: 2, h: 1, config: { text: 'Hallo' } }]), revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  const tile = await tileOf(container, 'w1');
  await fireEvent.click(screen.getByRole('button', { name: /^Einstellungen von/ }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Text'), { target: { value: 'Geändert' } });
  const backdrop = dialog.parentElement!;

  // Pressed inside the dialog, released beside it: stays open.
  await fireEvent.pointerDown(dialog);
  await fireEvent.click(backdrop);
  expect(screen.getByRole('dialog')).toBeTruthy();

  // A click on the backdrop: cancelled, nothing applied, focus back on the tile.
  await fireEvent.pointerDown(backdrop);
  await fireEvent.click(backdrop);
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(true);
  await waitFor(() => expect(document.activeElement).toBe(tile));
});

test('widget settings modal: a form with errors stays open and keeps what was entered', async () => {
  const base = getWidget('text')!;
  registry.registerBuiltin(
    {
      ...base.spec,
      type: 'x-test-required',
      configSchema: { type: 'object', required: ['city'], properties: { city: { type: 'string', title: 'Stadt' } } }
    },
    base.component
  );
  const layout: LayoutV2 = {
    version: 2,
    fit: false,
    sections: [
      { id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets: [{ id: 'w1', type: 'x-test-required', x: 0, y: 0, w: 2, h: 1, config: { city: 'Köln' } }] },
      { id: 's2', title: 'Küche', area_id: '', collapsible: false, widgets: [] }
    ]
  };
  serveDashboard({ phone: { layout, revision: 1, inherited_from: null } });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 2 });
  const { container } = renderEditor([]);
  await tileOf(container, 'w1');
  await fireEvent.click(screen.getByRole('button', { name: /^Einstellungen von/ }));
  const dialog = await screen.findByRole('dialog');
  const city = within(dialog).getByLabelText(/Stadt/) as HTMLInputElement;
  const section = within(dialog).getByLabelText('Abschnitt') as HTMLSelectElement;
  await fireEvent.change(section, { target: { value: 's2' } });
  await fireEvent.input(city, { target: { value: '' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Übernehmen' }));

  // Refused: the dialog stays, with the error and everything entered.
  expect(await within(dialog).findByRole('alert')).toBeTruthy();
  expect(screen.getByRole('dialog')).toBe(dialog);
  expect(section.value).toBe('s2');
  expect(city.value).toBe('');

  await fireEvent.input(city, { target: { value: 'Bonn' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Übernehmen' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = { layout: firstTabOf(calls.find((c) => c.method === 'PUT')!.body) };
  expect(put.layout.sections[1].widgets[0]).toMatchObject({ id: 'w1', config: { city: 'Bonn' } });
});

// --- sections side by side ---------------------------------------------------

const twoSections = (w1: LayoutV2['sections'][number]['widgets'], s2w?: number): LayoutV2 => ({
  version: 2,
  fit: false,
  sections: [
    { id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets: w1 },
    { id: 's2', title: 'Küche', area_id: '', collapsible: false, ...(s2w ? { w: s2w } : {}), widgets: [] }
  ]
});
const undo = () => fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
const sectionOf = (c: HTMLElement, wid: string) => c.querySelector(`[data-edit-tile="${wid}"]`)?.closest<HTMLElement>('[data-esection]')?.dataset.esection;

test('edit mode: a section width narrows its grid and its wider widgets; undo restores', async () => {
  serveDashboard({ phone: { layout: twoSections([{ id: 'w1', type: 'text', x: 0, y: 0, w: 4, h: 1 }]), revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  await tileOf(container, 'w1');
  const width = screen.getByLabelText('Breite von Abschnitt „Wohnzimmer“') as HTMLSelectElement;
  expect([...width.options].map((o) => o.textContent)).toEqual(['Volle Breite', '2/3 (3 Spalten)', '1/2 (2 Spalten)', '1/3 (1 Spalte)']);
  await fireEvent.change(width, { target: { value: '2' } });
  await waitFor(() => expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 2'));
  const s1 = container.querySelector<HTMLElement>('[data-esection="s1"]')!;
  expect(s1.style.gridColumn.replace(/\s+/g, ' ')).toBe('span 2');
  await undo();
  await waitFor(() => expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 4'));
});

test('edit mode: a tile dropped on another section moves there, narrowed to it, as one undo step', async () => {
  serveDashboard({ phone: { layout: twoSections([{ id: 'w1', type: 'text', x: 0, y: 0, w: 4, h: 1 }], 2), revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  const tile = await tileOf(container, 'w1');
  const target = container.querySelector<HTMLElement>('[data-section-grid="s2"]')!;
  const doc = document as Document & { elementFromPoint?: (x: number, y: number) => Element | null };
  const before = doc.elementFromPoint;
  doc.elementFromPoint = () => target;
  try {
    await fireEvent.pointerDown(tile, { button: 0, pointerId: 1, clientX: 0, clientY: 0 });
    await fireEvent.pointerMove(tile, { pointerId: 1, clientX: 0, clientY: 0 });
    expect(target.hasAttribute('data-drop-over')).toBe(true);
    await fireEvent.pointerUp(tile, { pointerId: 1, clientX: 0, clientY: 0 });
  } finally {
    doc.elementFromPoint = before;
  }
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s2'));
  expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 2');
  expect(target.hasAttribute('data-drop-over')).toBe(false);
  await undo();
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s1'));
  expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 4');
});

test('edit mode: sections reorder by dragging the handle', async () => {
  serveDashboard({ phone: { layout: twoSections([{ id: 'w1', type: 'text', x: 0, y: 0, w: 2, h: 1 }]), revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  await tileOf(container, 'w1');
  const order = () => [...container.querySelectorAll<HTMLElement>('[data-esection]')].map((s) => s.dataset.esection);
  expect(order()).toEqual(['s1', 's2']);
  const handle = container.querySelector<HTMLElement>('[data-esection="s2"] .section-handle')!;
  const onto = container.querySelector<HTMLElement>('[data-esection="s1"]')!;
  const doc = document as Document & { elementFromPoint?: (x: number, y: number) => Element | null };
  const before = doc.elementFromPoint;
  doc.elementFromPoint = () => onto;
  try {
    await fireEvent.pointerDown(handle, { button: 0, pointerId: 2, clientX: 0, clientY: 0 });
    await fireEvent.pointerMove(handle, { pointerId: 2, clientX: 0, clientY: 0 }); // top left half: before
    await fireEvent.pointerUp(handle, { pointerId: 2 });
  } finally {
    doc.elementFromPoint = before;
  }
  await waitFor(() => expect(order()).toEqual(['s2', 's1']));
  // A target spanning the whole row: its lower half means after (left edge or not).
  doc.elementFromPoint = () => onto;
  try {
    await fireEvent.pointerDown(handle, { button: 0, pointerId: 5, clientX: 0, clientY: 0 });
    await fireEvent.pointerMove(handle, { pointerId: 5, clientX: 0, clientY: 0.9 });
    await fireEvent.pointerUp(handle, { pointerId: 5 });
  } finally {
    doc.elementFromPoint = before;
  }
  await waitFor(() => expect(order()).toEqual(['s1', 's2']));
  await undo();
  await waitFor(() => expect(order()).toEqual(['s2', 's1']));
});

test('edit mode: the settings dialog moves a widget into a narrower section and narrows it', async () => {
  serveDashboard({ phone: { layout: twoSections([{ id: 'w1', type: 'text', x: 0, y: 0, w: 4, h: 1 }], 2), revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  await tileOf(container, 'w1');
  await fireEvent.click(screen.getByRole('button', { name: /^Einstellungen von/ }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.change(within(dialog).getByLabelText('Abschnitt'), { target: { value: 's2' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Übernehmen' }));
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s2'));
  expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('1 / 1 / span 1 / span 2');
});

test('edit mode: the drop cell comes from the pointer, the grab offset and the target grid; rows below its content clamp', async () => {
  const layout: LayoutV2 = {
    version: 2,
    fit: false,
    sections: [
      { id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets: [{ id: 'w1', type: 'text', x: 0, y: 0, w: 1, h: 1 }] },
      { id: 's2', title: 'Küche', area_id: '', collapsible: false, w: 3, widgets: [{ id: 't', type: 'text', x: 0, y: 0, w: 1, h: 1 }] }
    ]
  };
  serveDashboard({ phone: { layout, revision: 1, inherited_from: null } });
  const { container } = renderEditor([]);
  const tile = await tileOf(container, 'w1');
  const target = container.querySelector<HTMLElement>('[data-section-grid="s2"]')!;
  const rect = (left: number, top: number, width: number, height: number) =>
    ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;
  tile.getBoundingClientRect = () => rect(10, 20, 100, 72);
  Object.defineProperty(tile, 'offsetHeight', { value: 72, configurable: true });
  target.getBoundingClientRect = () => rect(100, 200, 390, 144);
  Object.defineProperty(target, 'clientWidth', { value: 390, configurable: true });
  const doc = document as Document & { elementFromPoint?: (x: number, y: number) => Element | null };
  const before = doc.elementFromPoint;
  doc.elementFromPoint = () => target;
  const drop = async (cx: number, cy: number) => {
    await fireEvent.pointerDown(tile, { button: 0, pointerId: 3, clientX: 30, clientY: 40 }); // grabbed 20/20 from the corner
    await fireEvent.pointerMove(tile, { pointerId: 3, clientX: cx, clientY: cy });
    await fireEvent.pointerUp(tile, { pointerId: 3, clientX: cx, clientY: cy });
  };
  try {
    // Corner at 100 + 260 (column 2 of 130 px) and 200 + 72 (row 1 of 72 px).
    await drop(100 + 20 + 260, 200 + 20 + 72);
  } finally {
    doc.elementFromPoint = before;
  }
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s2'));
  expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('2 / 3 / span 1 / span 1');

  // Far below the target's content: the first row after it (row 2 here = its content rows).
  await undo();
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s1'));
  const tile2 = container.querySelector<HTMLElement>('[data-edit-tile="w1"]')!;
  tile2.getBoundingClientRect = () => rect(10, 20, 100, 72);
  Object.defineProperty(tile2, 'offsetHeight', { value: 72, configurable: true });
  const target2 = container.querySelector<HTMLElement>('[data-section-grid="s2"]')!;
  target2.getBoundingClientRect = () => rect(100, 200, 390, 144);
  Object.defineProperty(target2, 'clientWidth', { value: 390, configurable: true });
  doc.elementFromPoint = () => target2;
  try {
    await fireEvent.pointerDown(tile2, { button: 0, pointerId: 4, clientX: 30, clientY: 40 });
    await fireEvent.pointerUp(tile2, { pointerId: 4, clientX: 120, clientY: 200 + 20 + 72 * 9 });
  } finally {
    doc.elementFromPoint = before;
  }
  await waitFor(() => expect(sectionOf(container, 'w1')).toBe('s2'));
  expect(gridArea(container.querySelector('[data-edit-tile="w1"]'))).toBe('2 / 1 / span 1 / span 1');
});

// --- tabs and subheader --------------------------------------------------------

type V3Tab = { id: string; subheader: { id: string; type: string; capability_id?: string; config?: Record<string, unknown> }[]; sections: LayoutV2['sections'] };

/** A dashboard with tabs EG (main) and OG; every form factor answers `layoutFor(ff)` (own unless given). */
function serveTabs(content: Record<string, { tabs: V3Tab[]; revision: number; inherited_from?: string | null }>) {
  routes['GET /dashboards/mein'] = (c) => {
    const ff = new URL(c.url, 'http://x').searchParams.get('form_factor') ?? 'desktop';
    const v = content[ff] ?? { tabs: [], revision: 0, inherited_from: 'desktop' };
    return json({
      dashboard,
      tabs: [{ id: 'main', title: 'EG', icon: '' }, { id: 'og', title: 'OG', icon: '' }],
      layout: { version: 3, fit: false, tabs: v.tabs },
      revision: v.revision,
      inherited_from: v.inherited_from ?? null
    });
  };
  routes['GET /admin/areas'] = () => json({ areas: [] });
}

const ogTab = (): V3Tab => ({
  id: 'og',
  subheader: [{ id: 'i9', type: 'info_health' }],
  sections: [{ id: 's9', title: 'Bad', area_id: '', collapsible: false, widgets: [{ id: 'w9', type: 'text', x: 0, y: 0, w: 1, h: 1 }] }]
});
const egTab = (subheader: V3Tab['subheader'] = []): V3Tab => ({ id: 'main', subheader, sections: layoutOf([]).sections });

test('tab ids come from the title: slug, unique, else tab-N', () => {
  expect(tabIdFor('Obergeschoss', [])).toBe('obergeschoss');
  expect(tabIdFor('Küche & Bad', [])).toBe('kueche-bad');
  expect(tabIdFor('OG', ['og'])).toBe('og-2');
  expect(tabIdFor('OG', ['og', 'og-2'])).toBe('og-3');
  expect(tabIdFor('!!!', ['main'])).toBe('tab-2');
  expect(tabIdFor('x'.repeat(50), [])).toHaveLength(32);
});

test('chips move by one place; unchanged at either end', () => {
  const subs = [{ id: 'a', type: 'info_health' }, { id: 'b', type: 'info_tasks' }];
  expect(moveChip(subs, 'a', 1).map((s) => s.id)).toEqual(['b', 'a']);
  expect(moveChip(subs, 'a', -1)).toBe(subs);
  expect(moveChip(subs, 'b', 1)).toBe(subs);
});

test('edit mode: a new tab with a chip is saved tabs first, then the layout with the chip in that tab', async () => {
  serveDashboard({ phone: { layout: layoutOf([]), revision: 4, inherited_from: null } });
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => json(c.body);
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 5 });
  renderEditor([]);
  await fireEvent.click(await screen.findByRole('button', { name: 'Tab hinzufügen' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Titel des Tabs'), { target: { value: 'Obergeschoss' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen' }));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Obergeschoss' }).getAttribute('aria-pressed')).toBe('true'));
  await fireEvent.click(screen.getByRole('button', { name: 'Info hinzufügen' }));
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Info: Probleme hinzufügen' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PUT').length).toBe(2));
  const puts = calls.filter((c) => c.method === 'PUT');
  expect(puts.map((c) => c.url.replace(/^\/api\/v1/, ''))).toEqual(['/admin/dashboards/dash1/tabs', '/admin/dashboards/dash1/layouts/phone']);
  // The implicit tab gets a title: a dashboard with two tabs shows both in its tab bar.
  expect(puts[0].body).toEqual({ tabs: [{ id: 'main', title: 'Übersicht', icon: '' }, { id: 'obergeschoss', title: 'Obergeschoss', icon: '' }] });
  const layout = (puts[1].body as { revision: number; layout: { tabs: V3Tab[] } });
  expect(layout.revision).toBe(4);
  expect(layout.layout.tabs.map((x) => x.id)).toEqual(['main', 'obergeschoss']);
  expect(layout.layout.tabs[1].subheader).toEqual([expect.objectContaining({ type: 'info_health' })]);
  expect(layout.layout.tabs[0].subheader).toEqual([]);
  await waitFor(() => expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(true));
});

test('drafts: removing a tab drops it from the draft of every form factor', async () => {
  serveTabs({
    desktop: { tabs: [egTab(), ogTab()], revision: 2 },
    tablet: { tabs: [egTab(), ogTab()], revision: 0, inherited_from: 'desktop' },
    phone: { tabs: [egTab(), ogTab()], revision: 7 }
  });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('phone');
  await d.select('tablet'); // inherited from desktop
  await d.select('desktop');
  expect(d.tabs.map((x) => x.id)).toEqual(['main', 'og']);
  d.selectTab('og');
  d.removeTab('og');
  expect(d.tabs.map((x) => x.id)).toEqual(['main']);
  expect(d.tabId).toBe('main');
  for (const ff of ['desktop', 'tablet', 'phone'] as const) {
    expect(d.draft(ff)!.history.current.tabs.map((x) => x.id)).toEqual(['main']);
  }
  // Only the tabs changed: the layouts on the server lose the tab with the tabs request.
  expect(d.dirty('desktop')).toBe(false);
  expect(d.anyDirty).toBe(true);
  // A new tab never takes the id of one removed but not saved yet (stored layouts still hold its content).
  expect(d.addTab('OG', 'Übersicht')).toBe('og-2');
});

test('drafts: after a tab was removed, layouts are saved with the revision the pruning gave them', async () => {
  let pruned = false;
  serveTabs({ desktop: { tabs: [egTab(), ogTab()], revision: 2 } });
  const served = routes['GET /dashboards/mein'];
  routes['GET /dashboards/mein'] = (c) => {
    if (!pruned) return served(c);
    return json({ dashboard, tabs: [{ id: 'main', title: 'EG', icon: '' }], layout: { version: 3, fit: false, tabs: [egTab()] }, revision: 3, inherited_from: null });
  };
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => {
    pruned = true;
    return json(c.body);
  };
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () => json({ revision: 4 });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.removeTab('og');
  d.apply(addSection(d.layout!, 'Neu').layout);
  expect(await d.save()).toBe('saved');
  const order = calls.map((c) => `${c.method} ${c.url.replace(/^\/api\/v1/, '').split('?')[0]}`);
  // Tabs first, then the revision after the pruning is read, then the layout.
  expect(order.slice(order.indexOf('PUT /admin/dashboards/dash1/tabs'))).toEqual([
    'PUT /admin/dashboards/dash1/tabs',
    'GET /dashboards/mein',
    'PUT /admin/dashboards/dash1/layouts/desktop'
  ]);
  const put = calls.find((c) => c.url.includes('/layouts/desktop'))!.body as { revision: number; layout: { tabs: V3Tab[] } };
  expect(put.revision).toBe(3);
  expect(put.layout.tabs.map((x) => x.id)).toEqual(['main']);
  expect(d.anyDirty).toBe(false);
});

test('drafts: a layout changed by someone else while a tab was removed is a conflict, not overwritten', async () => {
  let pruned = false;
  serveTabs({ desktop: { tabs: [egTab(), ogTab()], revision: 2 } });
  const served = routes['GET /dashboards/mein'];
  routes['GET /dashboards/mein'] = (c) => {
    if (!pruned) return served(c);
    const other = egTab([{ id: 'x1', type: 'info_tasks' }]);
    return json({ dashboard, tabs: [{ id: 'main', title: 'EG', icon: '' }], layout: { version: 3, fit: false, tabs: [other] }, revision: 5, inherited_from: null });
  };
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => {
    pruned = true;
    return json(c.body);
  };
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.removeTab('og');
  d.apply(addSection(d.layout!, 'Neu').layout);
  expect(await d.save()).toBe('conflict');
  expect(calls.some((c) => c.url.includes('/layouts/'))).toBe(false);
  expect(d.conflict).toBe(true);
});

test('edit mode: deleting a tab asks first and then removes it', async () => {
  serveTabs({ phone: { tabs: [egTab(), ogTab()], revision: 1 } });
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => json(c.body);
  renderEditor([]);
  await fireEvent.click(await screen.findByRole('button', { name: 'OG' }));
  await waitFor(() => expect(screen.getByDisplayValue('Bad')).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Tab löschen' }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).toContain('Der Tab „OG“ wird mit seinem Inhalt in allen Gerätetypen gelöscht.');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Tab löschen' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'OG' })).toBeNull());
  expect(screen.getByRole('button', { name: 'EG' }).getAttribute('aria-pressed')).toBe('true');
  // The last tab cannot be deleted.
  expect(screen.queryByRole('button', { name: 'Tab löschen' })).toBeNull();
});

test('edit mode: tabs can be renamed and moved', async () => {
  serveTabs({ phone: { tabs: [egTab(), ogTab()], revision: 1 } });
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => json(c.body);
  renderEditor([]);
  await fireEvent.click(await screen.findByRole('button', { name: 'OG' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Tab nach links' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Tab umbenennen' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Titel des Tabs'), { target: { value: 'Oben' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Übernehmen' }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ tabs: [{ id: 'og', title: 'Oben', icon: '' }, { id: 'main', title: 'EG', icon: '' }] });
  // Tab order alone changes no layout.
  expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(1);
});

test('edit mode: the subheader palette lists only info types, the section palette none', async () => {
  const temp = cap('t', 'temperature', { type: 'sensor', name: 'Temperatur' });
  serveDashboard({ phone: { layout: layoutOf([]), revision: 1, inherited_from: null } });
  renderEditor([dev(temp, 'Garten')]);
  await fireEvent.click(await screen.findByRole('button', { name: 'Info hinzufügen' }));
  let dialog = await screen.findByRole('dialog');
  const names = within(dialog).getAllByRole('button', { name: / hinzufügen$/ }).map((b) => b.getAttribute('aria-label'));
  expect(names.sort()).toEqual(
    [
      'Garten: Temperatur hinzufügen',
      'Info: Alle Lichter aus hinzufügen',
      'Info: Anzahl hinzufügen',
      'Info: Aufgaben hinzufügen',
      'Info: Kalenderauswahl hinzufügen',
      'Info: Leistung hinzufügen',
      'Info: Mittelwert hinzufügen',
      'Info: Nächster Termin hinzufügen',
      'Info: Probleme hinzufügen',
      'Info: Verbrauch heute hinzufügen',
      'Info: Wetter hinzufügen'
    ].sort()
  );
  expect(dialog.textContent).toContain('Info: Wert'); // the capability becomes an info_value chip
  expect(within(dialog).queryByLabelText('In Abschnitt')).toBeNull();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Schließen' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

  await fireEvent.click(screen.getAllByRole('button', { name: 'Widget hinzufügen' })[0]);
  dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).not.toContain('Info:');
});

test('edit mode: chips reorder with the move buttons and open their settings in the modal', async () => {
  serveDashboard({});
  routes['GET /dashboards/mein'] = () =>
    json({
      dashboard,
      tabs: [{ id: 'main', title: '', icon: '' }],
      layout: { version: 3, fit: false, tabs: [egTab([{ id: 'i1', type: 'info_health' }, { id: 'i2', type: 'info_count', config: { display_type: 'light' } }])] },
      revision: 1,
      inherited_from: null
    });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 2 });
  renderEditor([]);
  const left = await screen.findByRole('button', { name: '„Info: Probleme“ nach links' });
  expect(left.hasAttribute('disabled')).toBe(true);
  await fireEvent.click(screen.getByRole('button', { name: '„Info: Probleme“ nach rechts' }));
  await waitFor(() => expect(screen.getByRole('button', { name: '„Info: Anzahl: Lichter an“ nach links' }).hasAttribute('disabled')).toBe(true));

  await fireEvent.click(screen.getByRole('button', { name: 'Einstellungen von „Info: Anzahl: Lichter an“' }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).queryByLabelText('Abschnitt')).toBeNull();
  // The schema form names the display types in the viewer's language; counts can be limited to a room.
  const kind = within(dialog).getByLabelText(/^Anzeigeart/) as HTMLSelectElement;
  expect(kind.selectedOptions[0].textContent).toBe('Licht');
  expect(within(dialog).getByLabelText('Raum')).toBeTruthy();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Abbrechen' }));

  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = calls.find((c) => c.method === 'PUT')!.body as { layout: { tabs: V3Tab[] } };
  expect(put.layout.tabs[0].subheader.map((s) => s.id)).toEqual(['i2', 'i1']);
});

// --- review fixes ----------------------------------------------------------------

/** Tabs main and og; after the tabs PUT the core serves `after(ff)` (the pruned layouts). */
function servePruning(before: Record<string, { tabs: V3Tab[]; revision: number }>, after: (ff: string) => { tabs: V3Tab[]; revision: number }) {
  let pruned = false;
  serveTabs(before);
  const served = routes['GET /dashboards/mein'];
  routes['GET /dashboards/mein'] = (c) => {
    if (!pruned) return served(c);
    const ff = new URL(c.url, 'http://x').searchParams.get('form_factor') ?? 'desktop';
    const v = after(ff);
    return json({ dashboard, tabs: [{ id: 'main', title: 'EG', icon: '' }], layout: { version: 3, fit: false, tabs: v.tabs }, revision: v.revision, inherited_from: null });
  };
  routes['PUT /admin/dashboards/dash1/tabs'] = (c) => {
    pruned = true;
    return json(c.body);
  };
}

test('drafts: a failed revision read after a tab removal is read again on the next save', async () => {
  servePruning({ desktop: { tabs: [egTab(), ogTab()], revision: 2 } }, () => ({ tabs: [egTab()], revision: 3 }));
  const pruned = routes['GET /dashboards/mein'];
  let fail = true;
  routes['GET /dashboards/mein'] = (c) => {
    if (calls.some((x) => x.url.endsWith('/tabs')) && fail) {
      fail = false;
      return json({ error: { code: 'internal', message: 'boom' } }, 500);
    }
    return pruned(c);
  };
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = (c) =>
    (c.body as { revision: number }).revision === 3 ? json({ revision: 4 }) : json({ error: { code: 'layout_conflict' } }, 409);
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.removeTab('og');
  d.apply(addSection(d.layout!, 'Neu').layout);
  expect(await d.save()).toBe('error');
  expect(d.tabsDirty).toBe(false); // the tabs are stored
  expect(await d.save()).toBe('saved');
  expect(d.draft()!.revision).toBe(4);
  expect(d.anyDirty).toBe(false);
});

test('drafts: someone else changing a form factor not edited here does not stop saving the edited one', async () => {
  servePruning(
    { desktop: { tabs: [egTab(), ogTab()], revision: 2 }, phone: { tabs: [egTab(), ogTab()], revision: 5 } },
    (ff) => (ff === 'phone' ? { tabs: [egTab([{ id: 'x1', type: 'info_tasks' }])], revision: 7 } : { tabs: [egTab()], revision: 3 })
  );
  routes['PUT /admin/dashboards/dash1/layouts/desktop'] = () => json({ revision: 4 });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('phone');
  await d.select('desktop');
  d.removeTab('og');
  d.apply(addSection(d.layout!, 'Neu').layout);
  expect(await d.save()).toBe('saved');
  expect(calls.some((c) => c.url.includes('/layouts/phone'))).toBe(false);
  expect(calls.filter((c) => c.url.includes('form_factor=phone'))).toHaveLength(1); // loaded once, never re-read
  expect(d.draft('phone')!.conflict).toBe(false);
});

test('drafts: undo of a step on another tab shows that tab', async () => {
  serveTabs({ desktop: { tabs: [egTab(), ogTab()], revision: 1 } });
  const d = new EditorDrafts('dash1', 'mein');
  await d.select('desktop');
  d.selectTab('og');
  d.apply(addSection(d.layout!, 'Neu').layout);
  d.selectTab('main');
  d.undo();
  expect(d.tabId).toBe('og');
  d.selectTab('main');
  d.redo();
  expect(d.tabId).toBe('og');
});

test('new ids are unique in the whole layout: two tabs each get a chip', async () => {
  serveTabs({ phone: { tabs: [egTab([{ id: 'i-9', type: 'info_health' }]), ogTab()], revision: 1 } });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 2 });
  renderEditor([]);
  await fireEvent.click(await screen.findByRole('button', { name: 'OG' }));
  // Random numbers alternate: 0.25 gives "i-9", the id of the chip on tab EG; 0.5 gives "i-i".
  let n = 0;
  const spy = vi.spyOn(Math, 'random').mockImplementation(() => (n++ % 2 === 0 ? 0.5 : 0.25));
  try {
    await fireEvent.click(screen.getByRole('button', { name: 'Info hinzufügen' }));
    await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Info: Aufgaben hinzufügen' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  } finally {
    spy.mockRestore();
  }
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = calls.find((c) => c.method === 'PUT')!.body as { layout: { tabs: V3Tab[] } };
  const ids = put.layout.tabs.flatMap((x) => [...x.subheader.map((s) => s.id), ...x.sections.flatMap((s) => [s.id, ...s.widgets.map((w) => w.id)])]);
  expect(put.layout.tabs[1].subheader).toHaveLength(2);
  expect(new Set(ids).size).toBe(ids.length);
});

test('edit mode: a chip moved to the end keeps the keyboard focus on its other move button', async () => {
  serveTabs({ phone: { tabs: [egTab([{ id: 'i1', type: 'info_health' }, { id: 'i2', type: 'info_tasks' }]), ogTab()], revision: 1 } });
  renderEditor([]);
  const right = await screen.findByRole('button', { name: '„Info: Probleme“ nach rechts' });
  right.focus();
  await fireEvent.click(right);
  await waitFor(() => expect(document.activeElement?.getAttribute('aria-label')).toBe('„Info: Probleme“ nach links'));
});

// --- the chips are previews with their controls, reordered by dragging ------------------

const chipIds = (container: HTMLElement) => [...container.querySelectorAll<HTMLElement>('.chips [data-chip]')].map((e) => e.dataset.chip);

/** Lays the chips out in rows of `perRow` 100 x 40 boxes (happy-dom has no layout). */
function layoutChips(container: HTMLElement, perRow = 3) {
  container.querySelectorAll<HTMLElement>('.chips [data-chip]').forEach((el, i) => {
    const x = (i % perRow) * 110;
    const y = Math.floor(i / perRow) * 60;
    el.getBoundingClientRect = () => ({ left: x, top: y, right: x + 100, bottom: y + 40, width: 100, height: 40, x, y, toJSON: () => ({}) }) as DOMRect;
  });
}

const pointer = (el: Element, type: string, x: number, y: number, over: PointerEventInit = {}) =>
  fireEvent(el, new PointerEvent(type, { bubbles: true, cancelable: true, pointerId: 1, pointerType: 'mouse', button: 0, clientX: x, clientY: y, ...over }));

async function chipEditor(subheader: V3Tab['subheader']) {
  serveTabs({ phone: { tabs: [egTab(subheader), ogTab()], revision: 1 } });
  routes['PUT /admin/dashboards/dash1/layouts/phone'] = () => json({ revision: 2 });
  const r = renderEditor([]);
  await screen.findAllByRole('button', { name: '„Info: Probleme“ nach links' });
  layoutChips(r.container);
  return r;
}
const threeChips = () => [{ id: 'i1', type: 'info_health' }, { id: 'i2', type: 'info_tasks' }, { id: 'i3', type: 'info_health' }];

test('edit mode: a chip is the real chip (its content, not a text line) with a bar of controls', async () => {
  const { container } = await chipEditor(threeChips());
  const chip = container.querySelector<HTMLElement>('.chips [data-chip="i1"]')!;
  expect(chip.getAttribute('data-widget')).toBe('i1'); // rendered by ChipFrame
  expect(chip.querySelector('.surface')?.hasAttribute('inert')).toBe(true);
  expect(within(chip).getByRole('button', { name: '„Info: Probleme“ nach rechts' })).toBeTruthy();
  expect(within(chip).getByRole('button', { name: '„Info: Probleme“ entfernen' })).toBeTruthy();
});

test('edit mode: the all-off chip shows but a click on it sends nothing', async () => {
  const l = cap('l1', 'light', { state: { availability: 'available', reported: { on: true }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false } });
  serveTabs({ phone: { tabs: [egTab([{ id: 'i1', type: 'lights_off' }, { id: 'i2', type: 'info_health' }]), ogTab()], revision: 1 } });
  renderEditor([dev(l, 'Lampe')]);
  const chip = await waitFor(() => {
    const el = document.querySelector<HTMLElement>('.chips [data-chip="i1"]');
    if (!el) throw new Error('no chip');
    return el;
  });
  await fireEvent.click(chip);
  for (const b of chip.querySelectorAll('.surface button')) await fireEvent.click(b);
  expect(calls.filter((c) => c.method === 'POST')).toEqual([]);
});

test('edit mode: a conditional chip is marked, and dimmed while its condition does not hold', async () => {
  const sw = cap('s1', 'switch');
  serveTabs({
    phone: {
      tabs: [egTab([{ id: 'i1', type: 'info_health', visible_if: { capability_id: 's1', op: 'eq', value: 'on' } } as V3Tab['subheader'][number], { id: 'i2', type: 'info_tasks' }]), ogTab()],
      revision: 1
    }
  });
  const { container } = renderEditor([dev(sw, 'Schalter')]);
  const chip = await waitFor(() => {
    const el = container.querySelector<HTMLElement>('.chips [data-chip="i1"]');
    if (!el) throw new Error('no chip');
    return el;
  });
  expect(chip.querySelector('.cond-badge')?.textContent).toBe('bedingt');
  expect(chip.classList.contains('dimmed')).toBe(true); // the switch is off
  expect(container.querySelector('.chips [data-chip="i2"] .cond-badge')).toBeNull();
});

test('chips are reordered by dragging: the nearest position in the wrapped rows, one undo step', async () => {
  const { container } = await chipEditor(threeChips());
  const first = container.querySelector('.chips [data-chip="i1"]')!;
  pointer(first, 'pointerdown', 20, 20);
  pointer(first, 'pointermove', 40, 22);
  await waitFor(() => expect(container.querySelector('.chips [data-chip="i1"]')!.classList.contains('dragging')).toBe(true));
  pointer(first, 'pointermove', 280, 25); // right half of the third chip
  await waitFor(() => expect(container.querySelector('.chips [data-chip="i3"]')!.classList.contains('drop-after')).toBe(true));
  pointer(first, 'pointerup', 280, 25);
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i3', 'i1']));
  await fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']));
  expect((screen.getByRole('button', { name: 'Rückgängig' }) as HTMLButtonElement).disabled).toBe(true); // a single step
});

test('chip drag: a tap without movement changes nothing; Escape cancels', async () => {
  const { container } = await chipEditor(threeChips());
  const first = container.querySelector('.chips [data-chip="i1"]')!;
  pointer(first, 'pointerdown', 20, 20);
  pointer(first, 'pointermove', 23, 21); // under the threshold
  pointer(first, 'pointerup', 23, 21);
  expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']);
  expect((screen.getByRole('button', { name: 'Rückgängig' }) as HTMLButtonElement).disabled).toBe(true);

  pointer(first, 'pointerdown', 20, 20);
  pointer(first, 'pointermove', 60, 25);
  pointer(first, 'pointermove', 240, 25);
  await fireEvent.keyDown(window, { key: 'Escape' });
  pointer(first, 'pointerup', 240, 25);
  expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']);
  expect(container.querySelector('.chips .dragging')).toBeNull();
});

test('chip drag with a finger needs a short hold; moving first leaves the page scrolling', async () => {
  const { container } = await chipEditor(threeChips());
  const first = container.querySelector('.chips [data-chip="i1"]')!;
  const touch = { pointerType: 'touch' };
  vi.useFakeTimers();
  try {
    pointer(first, 'pointerdown', 20, 20, touch);
    pointer(first, 'pointermove', 20, 80, touch); // scroll
    vi.advanceTimersByTime(600);
    pointer(first, 'pointerup', 20, 80, touch);
    expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']);

    pointer(first, 'pointerdown', 20, 20, touch);
    vi.advanceTimersByTime(500); // held
    pointer(first, 'pointermove', 280, 25, touch);
    pointer(first, 'pointerup', 280, 25, touch);
  } finally {
    vi.useRealTimers();
  }
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i3', 'i1']));
});

test('chips move with Alt + arrow keys on their controls and announce the position of the total', async () => {
  const { container } = await chipEditor(threeChips());
  const right = within(container.querySelector<HTMLElement>('.chips [data-chip="i1"]')!).getByRole('button', { name: '„Info: Probleme“ nach rechts' });
  await fireEvent.keyDown(right, { key: 'ArrowRight', altKey: true });
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i1', 'i3']));
  await waitFor(() => expect(screen.getByText(/an Position 2 von 3 verschoben/)).toBeTruthy());
});

// --- K5: a chip is edited like a tile: its toolbar (the same TileTools), opened by a click ---------

const chipEl = (container: HTMLElement, id: string) => container.querySelector<HTMLElement>(`.chips [data-chip="${id}"]`)!;
const toolbarOf = (chip: HTMLElement) => chip.querySelector<HTMLElement>('[role="toolbar"]')!;

test('chip toolbar: the chip is a named group; a click selects it and shows the toolbar of the tiles (TileTools)', async () => {
  const { container } = await chipEditor(threeChips());
  const chip = chipEl(container, 'i2');
  expect(chip.getAttribute('role')).toBe('group');
  expect(chip.getAttribute('aria-label')).toBe('Info: Aufgaben');
  expect(chip.getAttribute('tabindex')).toBe('0');
  expect(chip.classList.contains('selected')).toBe(false);
  await fireEvent.click(chip);
  expect(chip.classList.contains('selected')).toBe(true);
  const bar = toolbarOf(chip);
  expect(bar.classList.contains('tools')).toBe(true);
  for (const name of ['ziehen, um es zu verschieben', 'nach links', 'nach rechts', 'Einstellungen von', 'duplizieren', 'entfernen']) {
    expect([...bar.querySelectorAll('button')].some((b) => b.getAttribute('aria-label')!.includes(name))).toBe(true);
  }
  // One chip at a time: selecting another moves the selection.
  await fireEvent.click(chipEl(container, 'i3'));
  expect(chip.classList.contains('selected')).toBe(false);
  expect(chipEl(container, 'i3').classList.contains('selected')).toBe(true);
});

test('chip toolbar: Enter and Space select the focused chip, Escape closes the toolbar and keeps the focus on the chip', async () => {
  const { container } = await chipEditor(threeChips());
  const chip = chipEl(container, 'i1');
  chip.focus();
  await fireEvent.keyDown(chip, { key: 'Enter' });
  expect(chip.classList.contains('selected')).toBe(true);
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(chip.classList.contains('selected')).toBe(false);
  await waitFor(() => expect(document.activeElement).toBe(chip));
  await fireEvent.keyDown(chip, { key: ' ' });
  expect(chip.classList.contains('selected')).toBe(true);
});

test('chip toolbar: left/right buttons and the arrow keys move; undo restores each step', async () => {
  const { container } = await chipEditor(threeChips());
  await fireEvent.click(chipEl(container, 'i1'));
  await fireEvent.click(within(toolbarOf(chipEl(container, 'i1'))).getByRole('button', { name: '„Info: Probleme“ nach rechts' }));
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i1', 'i3']));
  await fireEvent.keyDown(chipEl(container, 'i1'), { key: 'ArrowRight' });
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i3', 'i1']));
  await fireEvent.keyDown(chipEl(container, 'i1'), { key: 'ArrowLeft' });
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i1', 'i3']));
  await undo();
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i3', 'i1']));
  await undo();
  await undo();
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']));
});

test('chip toolbar: settings opens the settings modal of the chip', async () => {
  const { container } = await chipEditor(threeChips());
  await fireEvent.click(chipEl(container, 'i2'));
  await fireEvent.click(within(toolbarOf(chipEl(container, 'i2'))).getByRole('button', { name: 'Einstellungen von „Info: Aufgaben“' }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).toContain('Info: Aufgaben');
});

test('chip toolbar: duplicate puts a copy with its own id and settings right behind; selected and focused', async () => {
  const { container } = await chipEditor([
    { id: 'i1', type: 'info_health' },
    { id: 'i2', type: 'info_count', config: { display_type: 'light' } },
    { id: 'i3', type: 'info_tasks' }
  ]);
  await fireEvent.click(chipEl(container, 'i2'));
  await fireEvent.click(within(toolbarOf(chipEl(container, 'i2'))).getByRole('button', { name: /duplizieren/ }));
  await waitFor(() => expect(chipIds(container)).toHaveLength(4));
  const ids = chipIds(container) as string[];
  expect([ids[0], ids[1], ids[3]]).toEqual(['i1', 'i2', 'i3']);
  expect(new Set(ids).size).toBe(4);
  const copy = chipEl(container, ids[2]);
  expect(copy.classList.contains('selected')).toBe(true);
  await waitFor(() => expect(document.activeElement).toBe(copy));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = calls.find((c) => c.method === 'PUT')!.body as { layout: { tabs: V3Tab[] } };
  expect(put.layout.tabs[0].subheader[2]).toMatchObject({ type: 'info_count', config: { display_type: 'light' } });
  await undo();
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']));
});

test('chip toolbar: duplicate is off at the maximum number of chips', async () => {
  const many = Array.from({ length: 12 }, (_, i) => ({ id: `i${i + 1}`, type: 'info_health' }));
  const { container } = await chipEditor(many);
  await fireEvent.click(chipEl(container, 'i1'));
  expect((within(toolbarOf(chipEl(container, 'i1'))).getByRole('button', { name: /duplizieren/ }) as HTMLButtonElement).disabled).toBe(true);
});

test('chip toolbar: delete removes the chip without a question, one undo brings it back; the Delete key too', async () => {
  const { container } = await chipEditor(threeChips());
  await fireEvent.click(chipEl(container, 'i2'));
  await fireEvent.click(within(toolbarOf(chipEl(container, 'i2'))).getByRole('button', { name: /entfernen/ }));
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i3']));
  expect(screen.queryByRole('dialog')).toBeNull();
  await undo();
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i2', 'i3']));
  await fireEvent.keyDown(chipEl(container, 'i3'), { key: 'Delete' });
  await waitFor(() => expect(chipIds(container)).toEqual(['i1', 'i2']));
});

test('chip toolbar: a drag does not select the chip; a drag by the toolbar handle reorders', async () => {
  const { container } = await chipEditor(threeChips());
  const first = chipEl(container, 'i1');
  pointer(first, 'pointerdown', 20, 20);
  pointer(first, 'pointermove', 60, 25);
  pointer(first, 'pointermove', 280, 25);
  pointer(first, 'pointerup', 280, 25);
  await fireEvent.click(first); // the click that follows a drag
  await waitFor(() => expect(chipIds(container)).toEqual(['i2', 'i3', 'i1']));
  expect(chipEl(container, 'i1').classList.contains('selected')).toBe(false);

  await fireEvent.click(chipEl(container, 'i2'));
  const grip = within(toolbarOf(chipEl(container, 'i2'))).getByRole('button', { name: /ziehen, um es zu verschieben/ });
  pointer(grip, 'pointerdown', 20, 20);
  pointer(grip, 'pointermove', 280, 25);
  pointer(grip, 'pointerup', 280, 25);
  await waitFor(() => expect(chipIds(container)).toEqual(['i3', 'i2', 'i1']));
});

test('chip toolbar: a chip hidden by its visibility rule stays editable (dimmed, with the badge)', async () => {
  const sw = cap('s1', 'switch');
  serveTabs({
    phone: {
      tabs: [egTab([{ id: 'i1', type: 'info_health', visible_if: { capability_id: 's1', op: 'eq', value: 'on' } } as V3Tab['subheader'][number]]), ogTab()],
      revision: 1
    }
  });
  const { container } = renderEditor([dev(sw, 'Schalter')]);
  const chip = await waitFor(() => {
    const el = container.querySelector<HTMLElement>('.chips [data-chip="i1"]');
    if (!el) throw new Error('no chip');
    return el;
  });
  expect(chip.classList.contains('dimmed')).toBe(true);
  await fireEvent.click(chip);
  expect(within(toolbarOf(chip)).getByRole('button', { name: /entfernen/ })).toBeTruthy();
});
