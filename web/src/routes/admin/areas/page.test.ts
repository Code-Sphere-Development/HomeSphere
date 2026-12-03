// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' }
  });
let noFloors = false;
let noZones = false;
let calls: { method: string; url: string; body?: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  noFloors = false;
  noZones = false;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({
        method,
        url,
        body: init?.body ? JSON.parse(String(init.body)) : undefined
      });
      if (url === '/api/v1/admin/areas' && method === 'GET')
        return json({
          areas: [
            { id: 'b', name: 'Bad', position: 0, floor_id: 'og', zone_id: noZones ? null : 'w', device_count: 3 },
            { id: 'k', name: 'Küche', position: 5, floor_id: 'eg', zone_id: null },
            { id: 'g', name: 'Garten', position: 1, floor_id: null }
          ],
          zones: noZones ? [] : [
            { id: 'w', name: 'Wohnung', icon: '', address: '', latitude: null, longitude: null, radius_m: null, room_count: 1, device_count: 0 },
            { id: 'a', name: 'Arbeit', icon: '', address: '', latitude: null, longitude: null, radius_m: null, room_count: 0, device_count: 0 }
          ],
          floors: noFloors ? [] : [
            { id: 'eg', name: 'Erdgeschoss', level: 0, icon: '' },
            { id: 'og', name: 'Obergeschoss', level: 1, icon: '' }
          ]
        });
      if (method === 'PATCH' || method === 'POST') return json({});
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

// happy-dom does not resolve :checked, which Svelte's select binding reads.
const choose = async (select: HTMLSelectElement, value: string) => {
  const orig = select.querySelector.bind(select);
  select.querySelector = ((q: string) => (q === ':checked' ? [...select.options].find((o) => o.value === value) : orig(q))) as typeof select.querySelector;
  await fireEvent.change(select, { target: { value } });
};

const patches = () => calls.filter((c) => c.method === 'PATCH');

test('rooms are grouped by floor (level order), rooms without floor last; no manual order', async () => {
  render(Page);
  await waitFor(() => expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Erdgeschoss', 'Obergeschoss', 'Ohne Etage']));
  expect(screen.queryByRole('button', { name: /nach oben/ })).toBeNull();
});

test('each room shows how many devices it has (0 when the core sent none)', async () => {
  render(Page);
  const bad = (await screen.findByText('Bad')).closest('tr')!;
  expect(within(bad).getByText('3')).toBeTruthy();
  const kueche = screen.getByText('Küche').closest('tr')!;
  expect(within(kueche).getByText('0')).toBeTruthy();
  expect(screen.getAllByRole('columnheader', { name: /Geräte/ }).length).toBeGreaterThan(0);
});

test('the list shows the floor read-only; it is chosen in the edit dialog', async () => {
  render(Page);
  await screen.findByText('Küche');
  // No floor select in the rows: the only selects come with the dialog (and the phone sort bars of the tables).
  expect(screen.queryAllByRole('combobox').filter((c) => !c.closest('.sortbar'))).toHaveLength(0);
  expect(within(screen.getByRole('table', { name: 'Erdgeschoss' })).getByText('Erdgeschoss')).toBeTruthy();

  // Rows in floor order: Küche (EG), Bad (OG), Garten (without floor).
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[2]);
  await choose(screen.getByLabelText('Etage') as HTMLSelectElement, 'og');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(patches().at(-1)).toMatchObject({ url: '/api/v1/admin/areas/g', body: { name: 'Garten', floor_id: 'og' } }));
});

test('renaming a room sends its floor only when it changed (sending it fixes the floor against suggestions)', async () => {
  render(Page);
  await screen.findByText('Garten');
  for (const [row, id, name] of [
    [0, 'k', 'Wohnküche'],
    [2, 'g', 'Garten hinten']
  ] as const) {
    await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[row]);
    await fireEvent.input(screen.getByLabelText('Name'), { target: { value: name } });
    await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
    await waitFor(() => expect(patches().at(-1)).toMatchObject({ url: `/api/v1/admin/areas/${id}`, body: { name } }));
    expect(patches().at(-1)!.body).not.toHaveProperty('floor_id');
  }
});

test('without any floor: no floor heading, column or field; the floor page stays reachable', async () => {
  noFloors = true;
  render(Page);
  await screen.findByText('Küche');
  expect(screen.queryAllByRole('heading', { level: 2 })).toHaveLength(0);
  expect(screen.queryByRole('columnheader', { name: 'Etage' })).toBeNull();
  expect(screen.getByRole('link', { name: 'Etagen' })).toBeTruthy(); // a tab of the page
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[0]);
  expect(screen.queryByLabelText('Etage')).toBeNull();
  expect(screen.getByLabelText('Name')).toBeTruthy();
});

test('with a floor: the floor field is in the edit dialog and the column is shown', async () => {
  render(Page);
  await screen.findByText('Küche');
  expect(screen.getAllByRole('columnheader', { name: 'Etage' }).length).toBeGreaterThan(0);
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[0]);
  expect(screen.getByLabelText('Etage')).toBeTruthy();
});

test('rooms, floors and zones are tabs of the page', async () => {
  render(Page);
  await screen.findByText('Küche');
  const nav = screen.getByRole('navigation', { name: 'Räume' });
  expect(within(nav).getAllByRole('link').map((a) => a.textContent)).toEqual(['Räume', 'Etagen', 'Bereiche']);
});

test('the zone of a room is a column and a select in the edit dialog (sorted by name, optional)', async () => {
  render(Page);
  await screen.findByText('Küche');
  expect(screen.getAllByRole('columnheader', { name: 'Bereich' }).length).toBeGreaterThan(0);
  expect(within(screen.getByRole('table', { name: 'Obergeschoss' })).getByText('Wohnung')).toBeTruthy();
  // Rows in floor order: Küche (EG), Bad (OG, zone Wohnung), Garten.
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[1]);
  const select = screen.getByLabelText('Bereich') as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual(['Kein Bereich', 'Wohnung', 'Arbeit']);
  expect(select.value).toBe('w');
});

test('a zone is sent only when it changed; it can be set and cleared', async () => {
  render(Page);
  await screen.findByText('Küche');
  // Küche has no zone: choose one.
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[0]);
  await choose(screen.getByLabelText('Bereich') as HTMLSelectElement, 'a');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(patches().at(-1)).toMatchObject({ url: '/api/v1/admin/areas/k', body: { name: 'Küche', zone_id: 'a' } }));
  expect(patches().at(-1)!.body).not.toHaveProperty('floor_id');
  // Bad is in Wohnung: clear it.
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[1]);
  await choose(screen.getByLabelText('Bereich') as HTMLSelectElement, '');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(patches().at(-1)).toMatchObject({ url: '/api/v1/admin/areas/b', body: { name: 'Bad', zone_id: null } }));
  // Renaming alone leaves the zone out.
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[2]);
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Garten hinten' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(patches().at(-1)).toMatchObject({ url: '/api/v1/admin/areas/g', body: { name: 'Garten hinten' } }));
  expect(patches().at(-1)!.body).not.toHaveProperty('zone_id');
});

test('creating a room can assign a zone; without any zone there is no zone column or field', async () => {
  render(Page);
  await screen.findByText('Küche');
  await fireEvent.click(screen.getByRole('button', { name: 'Raum anlegen' }));
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Carport' } });
  await choose(screen.getByLabelText('Bereich') as HTMLSelectElement, 'w');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')).toMatchObject({ body: { name: 'Carport', zone_id: 'w' } }));
});

test('without any zone: no zone column or field', async () => {
  noZones = true;
  render(Page);
  await screen.findByText('Küche');
  expect(screen.queryByRole('columnheader', { name: 'Bereich' })).toBeNull();
  await fireEvent.click(screen.getAllByRole('button', { name: /^Bearbeiten: / })[0]);
  expect(screen.queryByLabelText('Bereich')).toBeNull();
});
