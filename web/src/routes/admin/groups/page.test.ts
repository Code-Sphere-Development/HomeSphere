// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/groups') } }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const cap = (id: string, device_id: string, type: string, name: string) => ({ id, device_id, type, name, key: id, display_override: '', display_type: type });
const devices = [
  { id: 'd-lamp', name: 'Stehlampe', area_id: null, is_group: false, capabilities: [cap('c-lamp', 'd-lamp', 'light', 'Licht')], sources: [] },
  { id: 'd-strip', name: 'Leiste', area_id: null, is_group: false, capabilities: [cap('c-s1', 'd-strip', 'switch', 'Dose 1'), cap('c-s2', 'd-strip', 'switch', 'Dose 2')], sources: [] },
  { id: 'd-temp', name: 'Thermometer', area_id: null, is_group: false, capabilities: [cap('c-temp', 'd-temp', 'sensor', 'Temperatur')], sources: [] },
  { id: 'g1', name: 'Wohnzimmer', area_id: null, is_group: true, capabilities: [cap('gc1', 'g1', 'light', 'Gruppe')], sources: [] },
  { id: 'd-win', name: 'Fenster Küche', area_id: null, is_group: false, capabilities: [{ ...cap('c-win', 'd-win', 'binary_sensor', 'Kontakt'), display_type: 'window' }], sources: [] },
  { id: 'd-door', name: 'Haustür', area_id: null, is_group: false, capabilities: [{ ...cap('c-door', 'd-door', 'binary_sensor', 'Kontakt'), display_type: 'door' }], sources: [] },
  { id: 'd-motion', name: 'Bewegungsmelder', area_id: null, is_group: false, capabilities: [{ ...cap('c-motion', 'd-motion', 'binary_sensor', 'Bewegung'), display_type: 'motion' }], sources: [] }
];
let calls: { method: string; url: string; body?: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/groups' && method === 'GET') return json({ groups: [{ id: 'g1', name: 'Wohnzimmer', area_id: null, capability_id: 'gc1', display_override: '', member_ids: ['c-lamp', 'c-s2'] }] });
      if (url === '/api/v1/admin/groups' && method === 'POST') return json({}, 201);
      if (url.startsWith('/api/v1/admin/groups/') && method === 'PATCH') return json({});
      if (url === '/api/v1/admin/areas') return json({ areas: [], floors: [] });
      if (url === '/api/v1/admin/devices') return json({ devices });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('creating a group sends capability ids; saving needs a member', async () => {
  render(Page);
  await screen.findByRole('button', { name: 'Bearbeiten' }); // loaded
  await fireEvent.click(screen.getByRole('button', { name: 'Gruppe anlegen' }));
  const dialog = screen.getByRole('dialog');
  expect(dialog.textContent).not.toContain('Thermometer'); // not switchable
  const save = screen.getByRole('button', { name: 'Speichern' }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  expect(screen.getByText('Mindestens ein Mitglied wählen.')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Abends' } });
  await fireEvent.click(screen.getByLabelText('Stehlampe'));
  await fireEvent.click(screen.getByLabelText('Dose 1'));
  await fireEvent.click(screen.getByLabelText('Wohnzimmer'));
  expect(save.disabled).toBe(false);
  await fireEvent.click(save);
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ name: 'Abends', member_ids: ['c-lamp', 'c-s1', 'gc1'] }));
});

test('editing ticks the existing members and does not offer the group itself', async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  expect((screen.getByLabelText('Stehlampe') as HTMLInputElement).checked).toBe(true);
  expect((screen.getByLabelText('Dose 2') as HTMLInputElement).checked).toBe(true);
  expect((screen.getByLabelText('Dose 1') as HTMLInputElement).checked).toBe(false);
  expect(screen.queryByLabelText('Wohnzimmer')).toBeNull();
});

test('the page belongs to Automatisierung: no tab row of "Geräte & Dienste"', async () => {
  render(Page);
  await screen.findByRole('heading', { level: 1, name: 'Gruppen' });
  expect(screen.queryByRole('navigation')).toBeNull();
  expect(screen.queryByRole('link', { name: 'Integrationen' })).toBeNull();
});

test('windows and doors form a contact group: lights are locked out, display offers window, door or automatic', async () => {
  render(Page);
  await screen.findByRole('button', { name: 'Bearbeiten' });
  await fireEvent.click(screen.getByRole('button', { name: 'Gruppe anlegen' }));
  const dialog = screen.getByRole('dialog');
  expect(dialog.textContent).not.toContain('Bewegungsmelder'); // not an opening
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Fenster' } });
  await fireEvent.click(screen.getByLabelText('Fenster Küche'));
  expect((screen.getByLabelText('Stehlampe') as HTMLInputElement).disabled).toBe(true); // no mixing
  expect((screen.getByLabelText('Haustür') as HTMLInputElement).disabled).toBe(false);
  const display = screen.getByLabelText('Darstellen als') as HTMLSelectElement;
  expect([...display.options].map((o) => o.value)).toEqual(['', 'window', 'door']);
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ name: 'Fenster', display_type: '', member_ids: ['c-win'] })); // automatic (door/window decided by the core)
});
