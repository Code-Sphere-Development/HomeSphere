// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

interface Call {
  method: string;
  url: string;
  body: unknown;
}

const SETTINGS = {
  session_lifetime: '720h',
  backup_schedule: '03:00',
  backup_keep: 7,
  backup_target_dir: '',
  'location.address': 'Alte Straße 1, Berlin',
  'location.latitude': 52.5,
  'location.longitude': 13.4,
  'location.timezone': 'Europe/Berlin'
};

function stub(places: unknown[] = []) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url.endsWith('/admin/settings') && method === 'GET') return new Response(JSON.stringify({ settings: SETTINGS }), { status: 200 });
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: { ...SETTINGS, ...(body as object) } }), { status: 200 });
      if (url.endsWith('/admin/location/geocode')) return new Response(JSON.stringify({ places }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

test('the backup plan is no longer part of the system settings', async () => {
  stub();
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  expect(screen.queryByText('Sicherungsplan')).toBeNull();
  expect(screen.queryByText(/Tägliche Sicherung um/)).toBeNull();
  expect(screen.getByText('Sitzungsdauer')).toBeTruthy(); // others are still there
});

test('location: address shown instead of coordinates, search and save in a dialog', async () => {
  const calls = stub([{ display_name: 'Neue Straße 2, Hamburg', lat: 53.55, lon: 10 }]);
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  expect(screen.queryByLabelText(/Breitengrad/)).toBeNull(); // not on the page itself
  const card = screen.getByRole('region', { name: 'Standort und Zeit' });
  await fireEvent.click(within(card).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/an OpenStreetMap \(Nominatim\) übertragen/)).toBeTruthy();
  await fireEvent.input(within(dialog).getByLabelText('Wohnadresse suchen'), { target: { value: 'Neue Straße 2' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  await fireEvent.click(await within(dialog).findByRole('radio', { name: /Neue Straße 2, Hamburg/ }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.url.endsWith('/admin/location/geocode'))!.body).toEqual({ query: 'Neue Straße 2' });
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({
    'location.address': 'Neue Straße 2, Hamburg',
    'location.latitude': 53.55,
    'location.longitude': 10
  });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.getByText('Neue Straße 2, Hamburg')).toBeTruthy();
});

test('location: too short a search is not sent, coordinates stay editable under Advanced', async () => {
  const calls = stub();
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  await fireEvent.click(within(screen.getByRole('region', { name: 'Standort und Zeit' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Wohnadresse suchen'), { target: { value: 'ab' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  expect(await within(dialog).findByText('Bitte 3 bis 200 Zeichen eingeben.')).toBeTruthy();
  expect(calls.some((c) => c.url.endsWith('/admin/location/geocode'))).toBe(false);
  await fireEvent.input(within(dialog).getByLabelText(/Breitengrad/), { target: { value: '48,1' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ 'location.address': '', 'location.latitude': 48.1 }) // a hand-set coordinate no longer matches the address;
});

test('location: an unreachable address search is explained', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: SETTINGS }), { status: 200 });
      if (url.endsWith('/admin/location/geocode') && init?.method === 'POST')
        return new Response(JSON.stringify({ error: { code: 'source_unreachable', message: 'upstream HTTP 503' } }), { status: 502 });
      return new Response('{}', { status: 200 });
    })
  );
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  await fireEvent.click(within(screen.getByRole('region', { name: 'Standort und Zeit' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Wohnadresse suchen'), { target: { value: 'Berlin' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  expect(await within(dialog).findByText('Die Adressensuche ist nicht erreichbar.')).toBeTruthy();
});

test('location: saving the dialog does not run the page save (other groups keep unsaved edits)', async () => {
  const calls = stub([{ display_name: 'Neue Straße 2, Hamburg', lat: 53.55, lon: 10 }]);
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  await fireEvent.input(screen.getByLabelText(/Sitzungsdauer/), { target: { value: '48h' } });
  await fireEvent.click(within(screen.getByRole('region', { name: 'Standort und Zeit' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Wohnadresse suchen'), { target: { value: 'Neue Straße 2' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  await fireEvent.click(await within(dialog).findByRole('radio', { name: /Neue Straße 2/ }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  const patches = calls.filter((c) => c.method === 'PATCH');
  expect(patches).toHaveLength(1);
  expect(Object.keys(patches[0].body as object).every((k) => k.startsWith('location.'))).toBe(true);
  expect((screen.getByLabelText(/Sitzungsdauer/) as HTMLInputElement).value).toBe('48h');
});

test('location: Enter in the search field searches instead of saving', async () => {
  const calls = stub([{ display_name: 'Neue Straße 2, Hamburg', lat: 53.55, lon: 10 }]);
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  await fireEvent.click(within(screen.getByRole('region', { name: 'Standort und Zeit' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  const input = within(dialog).getByLabelText('Wohnadresse suchen');
  await fireEvent.input(input, { target: { value: 'Neue Straße 2' } });
  await fireEvent.submit(input.closest('form')!);
  await within(dialog).findByRole('radio', { name: /Neue Straße 2/ });
  expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
  expect(screen.getByRole('dialog')).toBeTruthy();
});

test('location: changing a coordinate by hand after choosing a hit clears the address', async () => {
  const calls = stub([{ display_name: 'Neue Straße 2, Hamburg', lat: 53.55, lon: 10 }]);
  render(Page);
  await screen.findByText('Alte Straße 1, Berlin');
  await fireEvent.click(within(screen.getByRole('region', { name: 'Standort und Zeit' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Wohnadresse suchen'), { target: { value: 'Neue Straße 2' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Suchen' }));
  await fireEvent.click(await within(dialog).findByRole('radio', { name: /Neue Straße 2/ }));
  await fireEvent.input(within(dialog).getByLabelText(/Breitengrad/), { target: { value: '50' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ 'location.address': '', 'location.latitude': 50, 'location.longitude': 10 });
});
