// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/devices') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const cap = (id: string, display_type: string, availability: string) => ({ id, type: display_type, display_type, name: id, availability });
const dev = (id: string, name: string, area_id: string | null, plugin: string, caps: ReturnType<typeof cap>[], availability: string) => ({
  id,
  name,
  area_id,
  manufacturer: '',
  model: '',
  category: '',
  is_group: false,
  capabilities: caps,
  sources: [{ plugin_id: plugin, external_id: id, identifiers: [] }],
  availability
});

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/v1/admin/devices')
        return json({
          devices: [
            dev('d1', 'Stehlampe', 'k', 'hue', [cap('c1', 'light', 'available')], 'available'),
            dev('d2', 'Abstellkammer-Sensor', null, 'zigbee', [cap('c2', 'temperature', 'unavailable')], 'unavailable'),
            dev('d3', 'Markise', 'k', 'zigbee', [cap('c3', 'cover', 'available'), cap('c4', 'switch', 'unknown')], 'partial')
          ]
        });
      if (url === '/api/v1/admin/areas') return json({ areas: [{ id: 'k', name: 'Küche', position: 0, floor_id: 'eg' }], floors: [{ id: 'eg', name: 'EG', level: 0, icon: '' }] });
      if (url === '/api/v1/admin/merge-suggestions') return json({ suggestions: [] });
      if (url === '/api/v1/admin/plugins') return json({ plugins: [{ id: 'hue', name: { de: 'Philips Hue' } }, { id: 'zigbee', name: { de: 'Zigbee' } }] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const names = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelector('td')!.textContent!.trim());

test('devices first: name A–Z, properties, room with floor last; each name links to the device page', async () => {
  render(Page);
  await waitFor(() => expect(names()).toEqual(['Abstellkammer-Sensor', 'Markise', 'Stehlampe']));
  const heads = screen.getAllByRole('columnheader').map((h) => h.textContent!.replace(/[▲▼]/g, '').trim());
  expect(heads.slice(0, 6)).toEqual(['Gerät', 'Darstellungsart', 'Fähigkeiten', 'Integration', 'Verfügbarkeit', 'Raum']);
  expect(screen.getByRole('link', { name: 'Stehlampe' }).getAttribute('href')).toBe('/admin/devices/d1');
  expect(screen.getAllByText('Küche (EG)')).toHaveLength(2);
  expect(screen.getByText('Nicht erreichbar')).toBeTruthy();
  expect(screen.getByText('Philips Hue')).toBeTruthy();
});

test('filters hide behind "Filter"; active ones count, show as chips and reset', async () => {
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  expect(screen.queryByLabelText('Integration')).toBeNull();
  const toggle = screen.getByRole('button', { name: 'Filter' });
  await fireEvent.click(toggle);
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  // happy-dom lacks :checked on options, which Svelte's select binding reads.
  const sel = screen.getByLabelText('Integration') as HTMLSelectElement;
  const orig = sel.querySelector.bind(sel);
  sel.querySelector = ((q: string) => (q === ':checked' ? [...sel.options].find((o) => o.value === 'zigbee') : orig(q))) as typeof sel.querySelector;
  await fireEvent.change(sel, { target: { value: 'zigbee' } });
  await fireEvent.click(screen.getByLabelText('Nur Probleme'));
  await waitFor(() => expect(names()).toEqual(['Abstellkammer-Sensor', 'Markise']));
  expect(screen.getByRole('button', { name: 'Filter (2)' })).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter „Nur Probleme“ entfernen' }));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Filter (1)' })).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Filter zurücksetzen' }));
  await waitFor(() => expect(names()).toHaveLength(3));
});

test('the room column sorts by floor level, then room name, not by the label', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/v1/admin/devices')
        return json({
          devices: [
            dev('d1', 'Lampe Bad', 'bad', 'hue', [cap('c1', 'light', 'available')], 'available'),
            dev('d2', 'Sensor', null, 'hue', [cap('c2', 'temperature', 'available')], 'available'),
            dev('d3', 'Lampe Küche', 'kueche', 'hue', [cap('c3', 'light', 'available')], 'available'),
            dev('d4', 'Lampe Arbeit', 'arbeit', 'hue', [cap('c4', 'light', 'available')], 'available')
          ]
        });
      if (url === '/api/v1/admin/areas')
        return json({
          areas: [
            { id: 'bad', name: 'Bad', position: 0, floor_id: 'og' },
            { id: 'kueche', name: 'Küche', position: 1, floor_id: 'eg' },
            { id: 'arbeit', name: 'Arbeitszimmer', position: 2, floor_id: 'og' }
          ],
          floors: [
            { id: 'og', name: 'OG', level: 1, icon: '' },
            { id: 'eg', name: 'EG', level: 0, icon: '' }
          ]
        });
      if (url === '/api/v1/admin/merge-suggestions') return json({ suggestions: [] });
      if (url === '/api/v1/admin/plugins') return json({ plugins: [{ id: 'hue', name: { de: 'Philips Hue' } }] });
      return json({}, 404);
    })
  );
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(4));
  await fireEvent.click(screen.getByRole('button', { name: /^Raum/ }));
  // "Küche (EG)" before "Arbeitszimmer (OG)" and "Bad (OG)"; without a room last.
  await waitFor(() => expect(names()).toEqual(['Lampe Küche', 'Lampe Arbeit', 'Lampe Bad', 'Sensor']));
});

test('a disabled device carries a badge, has no availability and a status filter; the list has no disable/delete actions', async () => {
  const patches: { url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'PATCH') {
        patches.push({ url, body: JSON.parse(String(init.body)) });
        return json({});
      }
      if (url === '/api/v1/admin/devices')
        return json({
          devices: [
            { ...dev('d1', 'Stehlampe', null, 'hue', [cap('c1', 'light', 'available')], 'available'), disabled: false },
            { ...dev('d2', 'Alter Sensor', null, 'zigbee', [cap('c2', 'temperature', 'unavailable')], 'unavailable'), disabled: true }
          ]
        });
      if (url === '/api/v1/admin/areas') return json({ areas: [], floors: [] });
      if (url === '/api/v1/admin/merge-suggestions') return json({ suggestions: [] });
      if (url === '/api/v1/admin/plugins') return json({ plugins: [] });
      return json({}, 404);
    })
  );
  render(Page);
  await waitFor(() => expect(names()).toEqual(['Alter Sensor Deaktiviert', 'Stehlampe']));
  // A disabled device is not monitored: no "Nicht erreichbar", and no problem for the problem filter.
  expect(screen.queryByText('Nicht erreichbar')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter' }));
  await fireEvent.click(screen.getByLabelText('Nur Probleme'));
  await waitFor(() => expect(names()).toEqual([]));
  await fireEvent.click(screen.getByLabelText('Nur Probleme'));

  const sel = screen.getByLabelText('Status') as HTMLSelectElement;
  const orig = sel.querySelector.bind(sel);
  const pick = (value: string) => {
    sel.querySelector = ((q: string) => (q === ':checked' ? [...sel.options].find((o) => o.value === value) : orig(q))) as typeof sel.querySelector;
    return fireEvent.change(sel, { target: { value } });
  };
  await pick('active');
  await waitFor(() => expect(names()).toEqual(['Stehlampe']));
  await pick('disabled');
  await waitFor(() => expect(names()).toEqual(['Alter Sensor Deaktiviert']));

  // Enabling, disabling and deleting happen on the device's page only.
  expect(screen.queryByRole('button', { name: /Aktivieren|Deaktivieren|Löschen/ })).toBeNull();
  expect(patches).toEqual([]);
});

test('the list bar is the shared one: a search field "Geräte suchen" (label "Suche") next to the Filter button', async () => {
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  const search = screen.getByRole('searchbox', { name: 'Suche' }) as HTMLInputElement;
  expect(search.placeholder).toBe('Geräte suchen');
  expect(screen.getByRole('button', { name: 'Filter' })).toBeTruthy();
  await fireEvent.input(search, { target: { value: 'markise' } });
  expect(names()).toEqual(['Markise']);
});

test('a name wrapped in Markdown marks is shown cleaned and found by the cleaned text', async () => {
  const base = vi.mocked(fetch).getMockImplementation() as unknown as (url: string) => Promise<Response>;
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    const res = await base(url);
    if (url !== '/api/v1/admin/devices') return res;
    const data = await res.json();
    data.devices[0].name = '**ZX-2820**';
    return json(data);
  });
  render(Page);
  await waitFor(() => expect(names()).toContain('ZX-2820'));
  expect(screen.getByRole('link', { name: 'ZX-2820' })).toBeTruthy();
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'zx-28' } });
  expect(names()).toEqual(['ZX-2820']);
});

test('the integration column shows the plugin name (not its ID), sorts and filters by it; "Ohne Raum" is dimmed; "Unbekannt" explains itself', async () => {
  const base = vi.mocked(fetch).getMockImplementation() as unknown as (url: string) => Promise<Response>;
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    // the admin list is not reachable: the names come from the plugin list of the shell
    if (url === '/api/v1/admin/plugins') return json({}, 500);
    return base(url);
  });
  app.update((a) => ({
    ...a,
    plugins: [
      { plugin_id: 'hue', name: { de: 'Philips Hue' }, pages: [], actions: [] },
      { plugin_id: 'zigbee', name: { de: 'Zigbee-Funk' }, pages: [], actions: [] }
    ]
  }));
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  expect(screen.queryByText('hue')).toBeNull();
  expect(screen.getAllByText('Zigbee-Funk')).toHaveLength(2);
  const pluginCells = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelectorAll('td')[3].textContent!.trim());
  // sorted by the name shown: "Philips Hue" before "Zigbee-Funk" (the IDs would give the same, so sort down)
  await fireEvent.click(screen.getByRole('button', { name: /^Integration/ }));
  expect(pluginCells()).toEqual(['Philips Hue', 'Zigbee-Funk', 'Zigbee-Funk']);
  await fireEvent.click(screen.getByRole('button', { name: /^Integration/ }));
  expect(pluginCells()).toEqual(['Zigbee-Funk', 'Zigbee-Funk', 'Philips Hue']);
  // the search finds by the name shown
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'funk' } });
  expect(names()).toEqual(['Abstellkammer-Sensor', 'Markise']);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: '' } });
  // the room: text stays, but muted
  const noRoom = screen.getByText('Ohne Raum');
  expect(noRoom.classList.contains('meta')).toBe(true);
  app.update((a) => ({ ...a, plugins: [] }));
});

test('a device whose state is unknown carries a short explanation as tooltip', async () => {
  const base = vi.mocked(fetch).getMockImplementation() as unknown as (url: string) => Promise<Response>;
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    const res = await base(url);
    if (url !== '/api/v1/admin/devices') return res;
    const data = await res.json();
    data.devices[0].availability = 'unknown';
    return json(data);
  });
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  expect(screen.getByText('Unbekannt').closest('.avail')!.getAttribute('title')).toBe('Die Integration hat noch keinen Zustand gemeldet.');
  expect(screen.getByText('Nicht erreichbar').closest('.avail')!.hasAttribute('title')).toBe(false);
});

// The card form shows when the table itself is narrow (it measures its own width).
const narrow = (px: number) => vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(px);

test('narrow: one tidy card per device: icon + name, "Integration · Raum", state badge, up to 3 type chips then "+n", number of capabilities', async () => {
  const base = vi.mocked(fetch).getMockImplementation() as unknown as (url: string) => Promise<Response>;
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    const res = await base(url);
    if (url !== '/api/v1/admin/devices') return res;
    const data = await res.json();
    data.devices[0].capabilities = ['light', 'switch', 'temperature', 'battery', 'cover'].map((t, i) => cap(`x${i}`, t, 'available'));
    return json(data);
  });
  narrow(390);
  render(Page);
  await waitFor(() => expect(screen.getAllByRole('link', { name: /Stehlampe|Markise|Abstellkammer-Sensor/ })).toHaveLength(3));
  const row = screen.getByRole('link', { name: 'Stehlampe' }).closest('tr')!;
  // one cell, no "Label: value" pairs
  expect(row.querySelectorAll('td')).toHaveLength(1);
  expect(row.textContent).not.toContain('Verfügbarkeit');
  expect(within(row).getByText('Philips Hue · Küche (EG)')).toBeTruthy();
  expect(within(row).getByText('Erreichbar').closest('.state')!.classList.contains('available')).toBe(true);
  expect(row.querySelectorAll('.chip:not(.more)')).toHaveLength(3);
  expect(row.querySelector('.chip.more')!.textContent).toBe('+2');
  expect(within(row).getByText('5 Fähigkeiten')).toBeTruthy();
  // structure the layout relies on: icon and name side by side in one group, the badge beside the group (it wraps below it, the name never goes under the icon)
  const main = row.querySelector('.dhead > .dmain')!;
  expect(main.firstElementChild!.tagName.toLowerCase()).toBe('svg');
  expect(main.querySelector(':scope > a.dname')!.textContent).toBe('Stehlampe');
  expect(row.querySelector('.dhead > .state')).toBeTruthy();
  // the sorted list and the search stay what they were
  expect(screen.getAllByRole('link').map((a) => a.textContent).filter((x) => ['Abstellkammer-Sensor', 'Markise', 'Stehlampe'].includes(x!))).toEqual(['Abstellkammer-Sensor', 'Markise', 'Stehlampe']);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'markise' } });
  expect(screen.queryByRole('link', { name: 'Stehlampe' })).toBeNull();
  expect(screen.getByRole('link', { name: 'Markise' })).toBeTruthy();
  vi.restoreAllMocks();
});

test('wide: the table stays a table with its columns', async () => {
  narrow(1200);
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  expect(screen.getAllByRole('row')[1].querySelectorAll('td').length).toBeGreaterThan(1);
  expect(document.querySelector('.dcard')).toBeNull();
  vi.restoreAllMocks();
});
