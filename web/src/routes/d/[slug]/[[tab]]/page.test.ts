// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, type Me } from '$lib/stores/app';
import { goto } from '$app/navigation';
import Page from './+page.svelte';

// The route params (mutable per test: /d/mein or /d/mein/<tab>).
const params = vi.hoisted(() => ({ slug: 'mein', tab: undefined as string | undefined }));
vi.mock('$app/state', () => ({ page: { params } }));
vi.mock('$app/navigation', () => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

let template: string | null = null;
let kiosk = false;
let background: unknown = { kind: 'none' };
const calls: { method: string; url: string; body?: unknown }[] = [];
const section = (id: string, title: string, capId: string) => ({
  id,
  title,
  area_id: '',
  collapsible: false,
  widgets: [{ id: `w-${id}`, type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: capId }]
});
const oneTab = { tabs: [{ id: 'main', title: '', icon: '' }], layout: { version: 3, fit: false, tabs: [{ id: 'main', subheader: [], sections: [] }] } };
const twoTabs = {
  tabs: [
    { id: 'eg', title: 'Erdgeschoss', icon: '' },
    { id: 'og', title: 'Obergeschoss', icon: '' }
  ],
  layout: {
    version: 3,
    fit: false,
    tabs: [
      { id: 'eg', subheader: [], sections: [section('s1', 'Wohnzimmer', 'c1')] },
      { id: 'og', subheader: [{ id: 'i1', type: 'info_count', config: { display_type: 'light' } }], sections: [section('s2', 'Schlafzimmer', 'c2')] }
    ]
  }
};
const adminCap = (id: string, type: string, displayType: string) => ({ id, device_id: '', key: 'main', name: '', type, display_override: '', display_type: displayType, disabled: false });
const adminDevice = (id: string, name: string, caps: ReturnType<typeof adminCap>[], extra: Record<string, unknown> = {}) => ({
  id, name, area_id: null, manufacturer: '', model: '', category: '', is_group: false, disabled: false, capabilities: caps, sources: [{ plugin_id: 'tuya', external_id: id, identifiers: [] }], availability: 'available', ...extra
});
let adminDevices: unknown[] = [];
let served: typeof oneTab | typeof twoTabs = oneTab;
const capOf = (id: string) => ({
  id,
  device_id: `d-${id}`,
  key: 'main',
  name: '',
  type: 'light',
  display_type: 'light',
  security_relevant: false,
  require_pin: false,
  confirms_state: true,
  attributes: {},
  level: 'control',
  state: { availability: 'available', reported: { on: true }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands: []
});
const devices = ['c1', 'c2'].map((id) => ({ id: `d-${id}`, name: `Lampe ${id}`, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [capOf(id)] }));
const dashboard = {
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

function me(isAdmin: boolean): Me {
  return {
    id: 'u1',
    username: 'u',
    display_name: 'U',
    kind: 'human',
    locale: 'de',
    is_admin: isAdmin,
    role_ids: [],
    theme: 'auto',
    user_theme: null,
    ...(kiosk ? { client: { kiosk: true } } : {})
  } as Me;
}

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url, body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined });
      if (url.endsWith('/admin/dashboards/dash1') && init?.method === 'PATCH') return json({ ...dashboard, template });
      if (url.includes('/me/navigation')) return json({ items: [], start_dashboard_id: null });
      if (url.endsWith('/apps')) return json({ apps: [] });
      if (url.endsWith('/admin/dashboards/dash1/tabs') && init?.method === 'PUT') {
        // Saved tabs: the core prunes the removed tabs from the layouts.
        const body = JSON.parse(String(init.body)) as { tabs: { id: string }[] };
        const keep = new Set(body.tabs.map((x) => x.id));
        served = { tabs: twoTabs.tabs.filter((x) => keep.has(x.id)), layout: { ...twoTabs.layout, tabs: twoTabs.layout.tabs.filter((x) => keep.has(x.id)) } };
        return json(body);
      }
      if (url.includes('/dashboards/mein')) {
        return json({ dashboard: { ...dashboard, template, background }, ...served, revision: 1, inherited_from: null });
      }
      if (url.endsWith('/admin/devices') && (init?.method ?? 'GET') === 'GET') return json({ devices: adminDevices });
      if (url.includes('/admin/devices/') && init?.method === 'PATCH') return json({});
      if (url.endsWith('/admin/plugins')) return json({ plugins: [{ id: 'tuya', name: { de: 'Tuya', en: 'Tuya' } }] });
      if (url.endsWith('/devices')) return json({ devices });
      if (url.endsWith('/admin/areas')) return json({ areas: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
});

afterEach(() => {
  template = null;
  adminDevices = [];
  background = { kind: 'none' };
  calls.length = 0;
  kiosk = false;
  served = oneTab;
  params.tab = undefined;
  vi.unstubAllGlobals();
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
});

test('a user who is not an admin sees no edit button', async () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
});

test('an admin can switch the dashboard into edit mode', async () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  expect(await screen.findByRole('toolbar', { name: 'Dashboard bearbeiten' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  expect(await screen.findByRole('button', { name: 'Bearbeiten' })).toBeTruthy();
});

test('a standard dashboard has no edit button, not even for an admin (converted under Verwaltung only)', async () => {
  template = 'lighting';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
});

test('an empty Aufgaben dashboard says that no lists exist yet (admins get a link to create one), not that nothing may be seen', async () => {
  template = 'todo';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Es gibt noch keine Aufgabenlisten.')).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Liste anlegen' }).getAttribute('href')).toBe('/admin/tasks');
  expect(screen.queryByText('Hier gibt es (noch) nichts, was du sehen darfst.')).toBeNull();
});

test('for a user who is not an admin an empty Aufgaben dashboard says there are no tasks yet', async () => {
  template = 'todo';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Es gibt noch keine Aufgaben für dich.')).toBeTruthy();
  expect(screen.queryByRole('link', { name: 'Liste anlegen' })).toBeNull();
});

// --- header and tabs ------------------------------------------------------

test('a dashboard with one tab shows no tab bar', async () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('navigation', { name: 'Tabs' })).toBeNull();
});

test('two tabs: a tab bar of links, the first tab is shown at /d/<slug>', async () => {
  served = twoTabs;
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  const bar = await screen.findByRole('navigation', { name: 'Tabs' });
  const links = within(bar).getAllByRole('link');
  expect(links.map((a) => [a.textContent?.trim(), a.getAttribute('href')])).toEqual([
    ['Erdgeschoss', '/d/mein/eg'],
    ['Obergeschoss', '/d/mein/og']
  ]);
  expect(links[0].getAttribute('aria-current')).toBe('page');
  expect(links[1].getAttribute('aria-current')).toBeNull();
  expect(await screen.findByText('Wohnzimmer')).toBeTruthy();
  expect(screen.queryByText('Schlafzimmer')).toBeNull();
});

test('/d/<slug>/og shows the content and the subheader of that tab', async () => {
  served = twoTabs;
  params.tab = 'og';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Schlafzimmer')).toBeTruthy();
  expect(screen.queryByText('Wohnzimmer')).toBeNull();
  expect(screen.getByText('Lichter an')).toBeTruthy();
  const bar = screen.getByRole('navigation', { name: 'Tabs' });
  expect(within(bar).getByRole('link', { name: 'Obergeschoss' }).getAttribute('aria-current')).toBe('page');
});

test('an unknown tab shows the first tab (no error)', async () => {
  served = twoTabs;
  params.tab = 'keller';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Wohnzimmer')).toBeTruthy();
  expect(screen.queryByRole('alert')).toBeNull();
  const bar = screen.getByRole('navigation', { name: 'Tabs' });
  expect(within(bar).getByRole('link', { name: 'Erdgeschoss' }).getAttribute('aria-current')).toBe('page');
});

test('an empty tab list shows the first tab of the layout instead of loading forever', async () => {
  served = { ...twoTabs, tabs: [] } as unknown as typeof twoTabs;
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Wohnzimmer')).toBeTruthy();
  expect(screen.queryByText('Wird geladen …')).toBeNull();
});

test('kiosk mode hides the title but keeps the tab bar', async () => {
  served = twoTabs;
  kiosk = true;
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByRole('navigation', { name: 'Tabs' })).toBeTruthy();
  expect(screen.queryByRole('heading', { name: 'Mein Dashboard' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
});

test('saving with the shown tab deleted: the page at /d/<slug>/<deleted-id> shows the first tab', async () => {
  served = twoTabs;
  params.tab = 'og';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Obergeschoss' }).getAttribute('aria-pressed')).toBe('true'));
  await fireEvent.click(screen.getByRole('button', { name: 'Tab löschen' }));
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Tab löschen' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await screen.findByText('Gespeichert.');
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  expect(await screen.findByText('Wohnzimmer')).toBeTruthy();
  expect(screen.queryByText('Schlafzimmer')).toBeNull();
  expect(screen.queryByRole('alert')).toBeNull();
  // One tab left: no tab bar.
  expect(screen.queryByRole('navigation', { name: 'Tabs' })).toBeNull();
});

test('closing the editor shows the tab that was edited last', async () => {
  served = twoTabs;
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Obergeschoss' }));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Obergeschoss' }).getAttribute('aria-pressed')).toBe('true'));
  vi.mocked(goto).mockClear();
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  await waitFor(() => expect(goto).toHaveBeenCalledWith('/d/mein/og', { replace: true }));
});

// --- dashboard settings and background --------------------------------------

test('the settings pencil sits next to the title in edit mode only', async () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Dashboard-Einstellungen' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const pencil = await screen.findByRole('button', { name: 'Dashboard-Einstellungen' });
  // Next to the title: in the same title row as the heading.
  expect(pencil.parentElement?.querySelector('h1')?.textContent).toBe('Mein Dashboard');
});

test('a standard dashboard never shows the settings pencil', async () => {
  template = 'lighting';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Dashboard-Einstellungen' })).toBeNull();
});

test('saving the settings patches title, icon and background, then reloads the dashboard and the navigation', async () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Dashboard-Einstellungen' }));
  const dlg = await screen.findByRole('dialog', { name: 'Dashboard-Einstellungen' });
  await fireEvent.input(within(dlg).getByLabelText('Name'), { target: { value: 'Wohnung' } });
  await fireEvent.input(within(dlg).getByLabelText('Symbol'), { target: { value: 'home' } });
  await fireEvent.click(within(dlg).getByRole('radio', { name: 'Ozean' }));
  calls.length = 0;
  await fireEvent.click(within(dlg).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Dashboard-Einstellungen' })).toBeNull());
  const patch = calls.find((c) => c.method === 'PATCH');
  expect(patch?.url).toBe('/api/v1/admin/dashboards/dash1');
  // "home" is saved as the known icon name.
  expect(patch?.body).toEqual({ title: 'Wohnung', icon: 'mdi:home', nav_icon: '', show_in_sidebar: true, fill_gaps: true, background: { kind: 'preset', preset: 'ocean' } });
  await waitFor(() => expect(calls.some((c) => c.url.includes('/me/navigation'))).toBe(true));
  expect(calls.some((c) => c.url.includes('/dashboards/mein'))).toBe(true);
  // Still in edit mode.
  expect(screen.getByRole('toolbar', { name: 'Dashboard bearbeiten' })).toBeTruthy();
});

test('a preset background is drawn from its theme token behind the content', async () => {
  background = { kind: 'preset', preset: 'ocean' };
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const { container } = render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  const bg = container.querySelector<HTMLElement>('.dash-bg');
  expect(bg?.getAttribute('aria-hidden')).toBe('true');
  expect(bg?.getAttribute('style')).toContain('var(--dash-bg-ocean)');
  expect(bg?.querySelector('img')).toBeNull();
});

test('an image background shows the image under a dim layer', async () => {
  background = { kind: 'image', dim: 40, url: '/api/v1/dashboards/dash1/background-image?v=abc' };
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const { container } = render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  const bg = container.querySelector<HTMLElement>('.dash-bg');
  expect(bg?.querySelector('img')?.getAttribute('src')).toBe('/api/v1/dashboards/dash1/background-image?v=abc');
  expect(bg?.querySelector('img')?.getAttribute('alt')).toBe('');
  expect(bg?.querySelector<HTMLElement>('.dim')?.style.opacity).toBe('0.4');
});

test('no background: no background layer', async () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const { container } = render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(container.querySelector('.dash-bg')).toBeNull();
});

test('an image that fails to load leaves no dim layer behind', async () => {
  background = { kind: 'image', dim: 40, url: '/api/v1/dashboards/dash1/background-image?v=gone' };
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const { container } = render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  const img = container.querySelector<HTMLImageElement>('.dash-bg img');
  expect(img).not.toBeNull();
  await fireEvent.error(img!);
  await waitFor(() => expect(container.querySelector('.dash-bg')).toBeNull());
});

test('a preset over a kept image shows the preset, not the image', async () => {
  background = { kind: 'preset', preset: 'dusk', has_image: true, url: '/api/v1/dashboards/dash1/background-image?v=abc' };
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const { container } = render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(container.querySelector('.dash-bg')?.getAttribute('style')).toContain('var(--dash-bg-dusk)');
  expect(container.querySelector('.dash-bg img')).toBeNull();
});

test('an empty Beleuchtung dashboard explains itself; a user sees no administration elements', async () => {
  template = 'lighting';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByRole('heading', { level: 2, name: 'Noch keine Lichter' })).toBeTruthy();
  expect(screen.getByText('Dieses Dashboard zeigt alle Geräte vom Typ „Lampe / Licht“.')).toBeTruthy();
  expect(screen.queryByRole('link', { name: 'Gerät hinzufügen' })).toBeNull();
  expect(screen.queryByRole('link', { name: 'Alle Geräte' })).toBeNull();
  expect(screen.queryByText('Diese Geräte schalten vielleicht eine Lampe')).toBeNull();
  expect(calls.some((c) => c.url.includes('/admin/'))).toBe(false);
});

test('an empty Rollläden dashboard says what it would show', async () => {
  template = 'covers';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByRole('heading', { level: 2, name: 'Noch keine Rollläden' })).toBeTruthy();
  expect(screen.getByText('Dieses Dashboard zeigt Rollläden, Jalousien, Vorhänge, Markisen und motorisierte Fenster.')).toBeTruthy();
});

test('an admin gets the next steps and the lamp suggestions (switches and outlets without a category, five at most, by name)', async () => {
  template = 'lighting';
  adminDevices = [
    adminDevice('z', 'Zimmer-Stecker', [adminCap('c-z', 'switch', 'outlet')], { category: 'outlet' }),
    adminDevice('a', 'Aquarium', [adminCap('c-a', 'switch', 'switch')]),
    adminDevice('l', 'Schon Licht', [adminCap('c-l', 'switch', 'light')]),
    adminDevice('p', 'Telefon', [adminCap('c-p', 'switch', 'switch')], { category: 'phone' }),
    adminDevice('s', 'Sensor', [adminCap('c-s', 'sensor', 'temperature')]),
    ...['b', 'c', 'd', 'e', 'f'].map((x) => adminDevice(x, `Dose ${x}`, [adminCap(`c-${x}`, 'switch', 'switch')]))
  ];
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByRole('link', { name: 'Gerät hinzufügen' })).toHaveProperty('href', expect.stringContaining('/admin/geraete-dienste'));
  expect(screen.getByRole('link', { name: 'Alle Geräte' }).getAttribute('href')).toBe('/admin/devices');
  const buttons = await screen.findAllByRole('button', { name: /als Licht markieren/ });
  expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual([
    'Aquarium als Licht markieren',
    'Dose b als Licht markieren',
    'Dose c als Licht markieren',
    'Dose d als Licht markieren',
    'Dose e als Licht markieren'
  ]);
  expect(screen.getAllByText('Tuya').length).toBe(5);
});

test('"Als Licht" asks first and then sends only category lamp, then reloads the dashboard', async () => {
  template = 'lighting';
  adminDevices = [adminDevice('a', 'Aquarium', [adminCap('c-a', 'switch', 'switch')])];
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Aquarium als Licht markieren' }));
  expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
  const dialog = await screen.findByRole('dialog');
  const before = calls.filter((c) => c.url.includes('/dashboards/mein')).length;
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Als Licht markieren' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'PATCH')).toBeTruthy());
  const patch = calls.find((c) => c.method === 'PATCH')!;
  expect(patch.url).toContain('/admin/devices/a');
  expect(patch.body).toEqual({ category: 'lamp' });
  await waitFor(() => expect(calls.filter((c) => c.url.includes('/dashboards/mein')).length).toBeGreaterThan(before));
});
