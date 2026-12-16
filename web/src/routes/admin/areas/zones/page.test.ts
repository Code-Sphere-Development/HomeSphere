// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
let calls: { method: string; url: string; body?: any }[];
let places: unknown[];

const ZONES = [
  { id: 'w', name: 'Wohnung', icon: 'mdi:home-outline', address: 'Weg 1, Berlin', latitude: 52.5, longitude: 13.4, radius_m: 250, is_home: true, is_primary: true, room_count: 3, device_count: 12 },
  { id: 'a', name: 'Arbeit', icon: '', address: '', latitude: null, longitude: null, radius_m: null, is_home: false, is_primary: false, room_count: 0, device_count: 0 },
  { id: 'p', name: 'Parkplatz', icon: 'mdi:parking', address: '', latitude: 48.1, longitude: 11.5, radius_m: 50, is_home: true, is_primary: false, room_count: 1, device_count: 2 }
];

beforeEach(() => {
  locale.set('de');
  calls = [];
  places = [{ display_name: 'Hauptstraße 5, Hamburg', lat: 53.55, lon: 10 }];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/areas' && method === 'GET') return json({ areas: [], floors: [], zones: ZONES });
      if (url.endsWith('/admin/location/geocode')) return json({ places });
      if (method === 'POST' || method === 'PATCH') return json({});
      if (method === 'DELETE') return new Response(null, { status: 204 });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const writes = () => calls.filter((c) => ['POST', 'PATCH', 'DELETE'].includes(c.method) && !c.url.endsWith('/geocode'));

test('the tab row offers Räume, Etagen and Bereiche', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  const nav = screen.getByRole('navigation', { name: 'Räume' });
  expect(within(nav).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
    ['Räume', '/admin/areas'],
    ['Etagen', '/admin/areas/floors'],
    ['Bereiche', '/admin/areas/zones']
  ]);
});

test('the table shows the primary zone first, then sorts by name; place, radius and counts are shown', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  const rows = within(screen.getByRole('table', { name: 'Bereiche' })).getAllByRole('row').slice(1);
  expect(rows.map((r) => within(r).getAllByRole('cell')[0].textContent!.trim())).toEqual(['WohnungPrimär', 'Arbeit', 'ParkplatzZuhause']);
  const arbeit = within(rows[1]).getAllByRole('cell').map((c) => c.textContent!.trim());
  expect(arbeit.slice(0, 5)).toEqual(['Arbeit', 'ohne Ort', '', '0', '0']);
  const wohnung = within(rows[0]).getAllByRole('cell').map((c) => c.textContent!.trim());
  expect(wohnung.slice(0, 5)).toEqual(['WohnungPrimär', 'Weg 1, Berlin', '250 m', '3', '12']);
  expect(within(rows[2]).getAllByRole('cell')[1].textContent!.trim()).toBe('48.1, 11.5'); // no address: the coordinates
});

test('create: address search fills the place, radius preset, OpenStreetMap link, POST body', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  await fireEvent.click(screen.getByRole('button', { name: 'Bereich anlegen' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/an OpenStreetMap \(Nominatim\) übertragen/)).toBeTruthy();
  expect(within(dialog).queryByText('Radius')).toBeNull(); // no place yet: no radius
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Büro' } });
  await fireEvent.input(within(dialog).getByLabelText('Adresse suchen'), { target: { value: 'Hauptstraße 5' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  expect(calls.find((c) => c.url.endsWith('/geocode'))!.body).toEqual({ query: 'Hauptstraße 5' });
  await fireEvent.click(await within(dialog).findByRole('radio', { name: /Hauptstraße 5, Hamburg/ }));

  // Coordinates read-only with a link that opens OpenStreetMap safely.
  expect(within(dialog).getByText(/53.55, 10/)).toBeTruthy();
  const link = within(dialog).getByRole('link', { name: 'In OpenStreetMap ansehen' });
  expect(link.getAttribute('href')).toMatch(/^https:\/\/www\.openstreetmap\.org\/\?mlat=53\.55&mlon=10/);
  expect(link.getAttribute('rel')).toContain('noopener');

  // Default 100 m; presets and a free value.
  const radius = within(dialog).getByLabelText('Radius in Metern') as HTMLInputElement;
  expect(radius.value).toBe('100');
  expect(within(dialog).getAllByRole('button').filter((b) => /^\d+ m$/.test(b.textContent!.trim())).map((b) => b.textContent!.trim())).toEqual(['50 m', '100 m', '250 m', '500 m', '1000 m']);
  await fireEvent.click(within(dialog).getByRole('button', { name: '500 m' }));
  expect(radius.value).toBe('500');
  await fireEvent.input(radius, { target: { value: '750' } });

  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(1));
  expect(writes()[0]).toMatchObject({
    method: 'POST',
    url: '/api/v1/admin/zones',
    body: { name: 'Büro', icon: '', address: 'Hauptstraße 5, Hamburg', latitude: 53.55, longitude: 10, radius_m: 750, is_home: false, is_primary: false }
  });
});

test('validation: a radius outside 10 to 50000 is not sent; a too short search is not sent', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  await fireEvent.click(screen.getByRole('button', { name: 'Bereich anlegen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Adresse suchen'), { target: { value: 'ab' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  expect(await within(dialog).findByText('Bitte 3 bis 200 Zeichen eingeben.')).toBeTruthy();
  expect(calls.some((c) => c.url.endsWith('/geocode'))).toBe(false);

  await fireEvent.input(within(dialog).getByLabelText('Adresse suchen'), { target: { value: 'Hauptstraße 5' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  await fireEvent.click(await within(dialog).findByRole('radio', { name: /Hamburg/ }));
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'X' } });
  for (const bad of ['5', '50001', '12.5']) {
    await fireEvent.input(within(dialog).getByLabelText('Radius in Metern'), { target: { value: bad } });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
    expect(await within(dialog).findByText('10 bis 50000 Meter.', { selector: '[role=alert]' })).toBeTruthy();
  }
  expect(writes()).toHaveLength(0);
});

test('edit: a zone without a place is saved without coordinates; removing a place clears it', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Arbeit' }));
  let dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Arbeitsplatz' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(1));
  expect(writes()[0]).toMatchObject({ method: 'PATCH', url: '/api/v1/admin/zones/a', body: { name: 'Arbeitsplatz', latitude: null, longitude: null, radius_m: null, address: '', is_home: false } });

  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Parkplatz' }));
  dialog = screen.getByRole('dialog');
  expect((within(dialog).getByLabelText('Radius in Metern') as HTMLInputElement).value).toBe('50');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Ort entfernen' }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(2));
  expect(writes()[1]).toMatchObject({ url: '/api/v1/admin/zones/p', body: { name: 'Parkplatz', latitude: null, longitude: null, radius_m: null, address: '', is_home: true, is_primary: false } });
});

test('delete asks first and tells that rooms stay', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  await fireEvent.click(screen.getByRole('button', { name: 'Löschen: Parkplatz' }));
  expect(screen.getByText(/Seine Räume und Geräte bleiben erhalten/)).toBeTruthy();
  expect(writes()).toHaveLength(0);
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Löschen' }));
  await waitFor(() => expect(writes()).toEqual([expect.objectContaining({ method: 'DELETE', url: '/api/v1/admin/zones/p' })]));
});

test('home zones carry a badge; the checkbox is sent with the zone', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  expect(screen.getAllByTestId('home-badge')).toHaveLength(1);
  expect(within(screen.getAllByRole('row').find((r) => r.textContent!.includes('Parkplatz'))!).getByTestId('home-badge').textContent).toBe('Zuhause');

  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Arbeit' }));
  const dialog = screen.getByRole('dialog');
  const box = within(dialog).getByLabelText('Zählt als Zuhause') as HTMLInputElement;
  expect(box.checked).toBe(false);
  expect(within(dialog).getByText('Wer sich in dieser Zone aufhält, gilt als anwesend.')).toBeTruthy();
  await fireEvent.click(box);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(1));
  expect(writes()[0]).toMatchObject({ method: 'PATCH', url: '/api/v1/admin/zones/a', body: { is_home: true } });

  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Parkplatz' }));
  expect((within(screen.getByRole('dialog')).getByLabelText('Zählt als Zuhause') as HTMLInputElement).checked).toBe(true);
});

test('the primary zone has a badge, cannot be deleted, keeps its place and always counts as home', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  expect(screen.getAllByTestId('primary-badge')).toHaveLength(1);
  const del = screen.getByRole('button', { name: 'Löschen: Wohnung' }) as HTMLButtonElement;
  expect(del.disabled).toBe(true);
  expect(del.title).toBe('Der primäre Bereich lässt sich nicht löschen. Setze zuerst einen anderen als primär.');
  expect((screen.getByRole('button', { name: 'Löschen: Arbeit' }) as HTMLButtonElement).disabled).toBe(false);

  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Wohnung' }));
  const dialog = screen.getByRole('dialog');
  expect((within(dialog).getByLabelText('Primärer Bereich') as HTMLInputElement).checked).toBe(true);
  const home = within(dialog).getByLabelText('Zählt als Zuhause') as HTMLInputElement;
  expect(home.checked).toBe(true);
  expect(home.disabled).toBe(true);
  expect(within(dialog).getByText('Der primäre Bereich zählt immer als Zuhause.')).toBeTruthy();
  expect((within(dialog).getByRole('button', { name: 'Ort entfernen' }) as HTMLButtonElement).disabled).toBe(true);
  expect(within(dialog).getByText('Ein primärer Bereich braucht einen Ort.')).toBeTruthy();
  expect(within(dialog).queryByTestId('primary-replaces')).toBeNull(); // it is the primary one itself
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(1));
  expect(writes()[0]).toMatchObject({ method: 'PATCH', url: '/api/v1/admin/zones/w', body: { is_home: true, is_primary: true } });
});

test('primary needs a place; making another zone primary says which one it was', async () => {
  render(Page);
  await screen.findByText('Wohnung');
  // Arbeit has no place: the switch is off limits.
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Arbeit' }));
  let dialog = screen.getByRole('dialog');
  const sw = within(dialog).getByLabelText('Primärer Bereich') as HTMLInputElement;
  expect(sw.disabled).toBe(true);
  expect(within(dialog).getByTestId('primary-needs-place').textContent).toBe('Lege zuerst einen Ort fest.');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Abbrechen' }));

  // Parkplatz has one.
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten: Parkplatz' }));
  dialog = screen.getByRole('dialog');
  const box = within(dialog).getByLabelText('Primärer Bereich') as HTMLInputElement;
  expect(box.disabled).toBe(false);
  expect(within(dialog).queryByTestId('primary-replaces')).toBeNull();
  await fireEvent.click(box);
  expect(within(dialog).getByTestId('primary-replaces').textContent).toContain('„Wohnung“ ist bisher primär');
  const home = within(dialog).getByLabelText('Zählt als Zuhause') as HTMLInputElement;
  expect(home.checked && home.disabled).toBe(true);
  // Taking it back clears the hint and unlocks the checkbox.
  await fireEvent.click(box);
  expect(within(dialog).queryByTestId('primary-replaces')).toBeNull();
  expect(home.disabled).toBe(false);
  await fireEvent.click(box);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(writes()).toHaveLength(1));
  expect(writes()[0]).toMatchObject({ method: 'PATCH', url: '/api/v1/admin/zones/p', body: { is_home: true, is_primary: true } });
});
