// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/groups') } }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const cap = (id: string, device_id: string, type: string, name: string) => ({ id, device_id, type, name, key: id, display_override: '', display_type: type });
const dev = (id: string, name: string, area_id: string | null, capabilities: unknown[], is_group = false, plugin = 'zigbee') => ({ id, name, area_id, is_group, capabilities, sources: is_group ? [] : [{ plugin_id: plugin, external_id: id, identifiers: [] }] });
const devices = [
  dev('d-lamp', 'Stehlampe Küche', 'k', [cap('c-lamp', 'd-lamp', 'light', 'Licht')]),
  dev('d-ceil', 'Deckenlampe', 'k', [cap('c-ceil', 'd-ceil', 'light', 'Licht')]),
  dev('d-bed', 'Nachttisch', 'b', [cap('c-bed', 'd-bed', 'light', 'Licht')]),
  dev('d-strip', 'Leiste', null, [cap('c-s1', 'd-strip', 'switch', 'Dose 1'), cap('c-s2', 'd-strip', 'switch', 'Dose 2')]),
  dev('d-temp', 'Thermometer', null, [cap('c-temp', 'd-temp', 'sensor', 'Temperatur')]),
  dev('g1', 'Wohnzimmer', null, [cap('gc1', 'g1', 'light', 'Gruppe')], true),
  dev('g2', 'Fenster unten', null, [{ ...cap('gc2', 'g2', 'binary_sensor', 'Gruppe'), display_type: 'window' }], true),
  dev('d-win', 'Fenster Küche', 'k', [{ ...cap('c-win', 'd-win', 'binary_sensor', 'Kontakt'), display_type: 'window' }]),
  dev('d-door', 'Haustür', null, [{ ...cap('c-door', 'd-door', 'binary_sensor', 'Kontakt'), display_type: 'door' }]),
  dev('d-motion', 'Bewegungsmelder', null, [{ ...cap('c-motion', 'd-motion', 'binary_sensor', 'Bewegung'), display_type: 'motion' }])
];
// Wohnzimmer mixes a light and a switch (allowed for existing groups); Fenster unten is a contact group.
const groupList = [
  { id: 'g1', name: 'Wohnzimmer', area_id: null, capability_id: 'gc1', display_override: '', member_ids: ['c-lamp', 'c-s2'] },
  { id: 'g2', name: 'Fenster unten', area_id: null, capability_id: 'gc2', display_override: '', member_ids: ['c-win'] }
];
let calls: { method: string; url: string; body?: unknown }[];
let patchResponse: () => Response;

beforeEach(() => {
  locale.set('de');
  calls = [];
  patchResponse = () => json({});
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/groups' && method === 'GET') return json({ groups: groupList });
      if (url === '/api/v1/admin/groups' && method === 'POST') return json({}, 201);
      if (url.startsWith('/api/v1/admin/groups/') && method === 'PATCH') return patchResponse();
      if (url === '/api/v1/admin/areas')
        return json({
          areas: [
            { id: 'k', name: 'Küche', position: 0, floor_id: null },
            { id: 'b', name: 'Bad', position: 1, floor_id: null }
          ],
          floors: []
        });
      if (url === '/api/v1/admin/devices') return json({ devices });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const dialog = () => screen.getByRole('dialog');
const box = (name: string | RegExp) => within(dialog()).getByRole('checkbox', { name }) as HTMLInputElement;
const hasBox = (name: string | RegExp) => within(dialog()).queryByRole('checkbox', { name });
const create = async () => {
  render(Page);
  await screen.findAllByRole('button', { name: 'Bearbeiten' }); // loaded
  await fireEvent.click(screen.getByRole('button', { name: 'Gruppe anlegen' }));
};
/** Step 1 -> 2 with a kind and a name. */
const toMembers = async (kind: string, name: string) => {
  await fireEvent.click(within(dialog()).getByRole('radio', { name: kind }));
  await fireEvent.input(within(dialog()).getByLabelText('Name'), { target: { value: name } });
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Weiter: Mitglieder' }));
};

test('the table names the kind of each group', async () => {
  render(Page);
  const table = await screen.findByRole('table');
  expect(within(table).getByRole('columnheader', { name: /Art/ })).toBeTruthy();
  expect(within(table).getByText('Lichter & Schalter')).toBeTruthy();
  expect(within(table).getByText('Fenster & Türen')).toBeTruthy();
});

test('step 1: three kinds as a radio group, "Weiter" needs a name; step 2 lists only that kind, by room', async () => {
  await create();
  const kinds = within(dialog()).getAllByRole('radio');
  expect(kinds.map((r) => r.getAttribute('value'))).toEqual(['light', 'switch', 'contact']);
  expect(within(dialog()).getByRole('radiogroup')).toBeTruthy();
  expect((kinds[0] as HTMLInputElement).checked).toBe(true);
  const next = within(dialog()).getByRole('button', { name: 'Weiter: Mitglieder' }) as HTMLButtonElement;
  expect(next.disabled).toBe(true);
  expect(within(dialog()).getByText('Gib einen Namen ein, um fortzufahren.')).toBeTruthy();
  await toMembers('Lichter', 'Abends');
  // only lights (and light groups), no switches, windows or sensors
  expect(hasBox('Stehlampe')).toBeTruthy();
  expect(hasBox('Deckenlampe')).toBeTruthy();
  expect(hasBox('Nachttisch')).toBeTruthy();
  expect(hasBox('Wohnzimmer')).toBeTruthy(); // a light group
  expect(hasBox(/Dose/)).toBeNull();
  expect(hasBox(/Fenster/)).toBeNull();
  expect(dialog().textContent).not.toContain('Thermometer');
  // one named group per room (rooms by name without floors, without a room last)
  const rooms = within(dialog()).getAllByRole('group').filter((g) => g.hasAttribute('aria-labelledby'));
  expect(rooms.map((g) => g.textContent?.trim().split(/\d/)[0].trim())).toEqual(['Bad', 'Küche', 'Ohne Raum']);
  expect(within(dialog()).getByText('4 Lichter in 3 Räumen')).toBeTruthy();
  expect(within(dialog()).getByRole('searchbox', { name: 'Lichter suchen …' })).toBeTruthy();
});

test('"Schalter & Steckdosen" lists only switches', async () => {
  await create();
  await toMembers('Schalter & Steckdosen', 'Dosen');
  expect(hasBox('Leiste · Dose 1')).toBeTruthy();
  expect(hasBox('Stehlampe')).toBeNull();
  expect(hasBox('Fenster')).toBeNull();
});

test('saving needs name and members and says what is missing; the footer sums up', async () => {
  await create();
  await toMembers('Lichter', 'Abends');
  const save = within(dialog()).getByRole('button', { name: 'Speichern' }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  expect(within(dialog()).getByText('Es fehlt noch mindestens ein Mitglied.')).toBeTruthy();
  expect(within(dialog()).getByText('Mindestens ein Mitglied wählen.')).toBeTruthy();
  await fireEvent.input(within(dialog()).getByLabelText('Name'), { target: { value: '' } });
  expect(within(dialog()).getByText('Es fehlen noch ein Name und mindestens ein Mitglied.')).toBeTruthy();
  await fireEvent.input(within(dialog()).getByLabelText('Name'), { target: { value: 'Abends' } });
  await fireEvent.click(box('Stehlampe'));
  await fireEvent.click(box('Nachttisch'));
  expect(save.disabled).toBe(false);
  expect(within(dialog()).getByText('Abends · 2 Lichter')).toBeTruthy();
  expect(within(dialog()).getByText('2 ausgewählt')).toBeTruthy();
  expect(within(dialog()).getByText('1 in Bad · 1 in Küche')).toBeTruthy();
  await fireEvent.click(save);
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ name: 'Abends', area_id: '', display_type: '', member_ids: ['c-lamp', 'c-bed'] }));
});

test('"Zurück" keeps what was entered; a chip and "Alle entfernen" remove members', async () => {
  await create();
  await toMembers('Lichter', 'Abends');
  await fireEvent.click(box('Deckenlampe'));
  await fireEvent.click(box('Stehlampe'));
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Deckenlampe entfernen' }));
  expect(box('Deckenlampe').checked).toBe(false);
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Zurück' }));
  expect((within(dialog()).getByLabelText('Name') as HTMLInputElement).value).toBe('Abends');
  expect((within(dialog()).getByRole('radio', { name: 'Lichter' }) as HTMLInputElement).checked).toBe(true);
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Weiter: Mitglieder' }));
  expect(box('Stehlampe').checked).toBe(true);
  expect(box('Deckenlampe').checked).toBe(false);
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Alle entfernen' }));
  expect(box('Stehlampe').checked).toBe(false);
  expect(within(dialog()).getByText('0 ausgewählt')).toBeTruthy();
});

test('going back and choosing another kind drops the members of the old kind', async () => {
  await create();
  await toMembers('Lichter', 'X');
  await fireEvent.click(box('Stehlampe'));
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Zurück' }));
  await fireEvent.click(within(dialog()).getByRole('radio', { name: 'Schalter & Steckdosen' }));
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Weiter: Mitglieder' }));
  expect(within(dialog()).getByText('0 ausgewählt')).toBeTruthy();
});

test('the room checkbox takes all lights of the room and is half checked after one is removed', async () => {
  await create();
  await toMembers('Lichter', 'Küche');
  const room = () => within(dialog()).getByRole('checkbox', { name: 'Alle Lichter in Küche' }) as HTMLInputElement;
  await fireEvent.click(room());
  expect(box('Stehlampe').checked && box('Deckenlampe').checked).toBe(true);
  expect(room().checked).toBe(true);
  await fireEvent.click(box('Deckenlampe'));
  expect(room().indeterminate).toBe(true);
  expect(within(dialog()).getByText('1 von 2')).toBeTruthy();
});

test('"Nur ausgewählte" and the search by device and room', async () => {
  await create();
  await toMembers('Lichter', 'X');
  await fireEvent.click(box('Nachttisch'));
  await fireEvent.click(within(dialog()).getByRole('checkbox', { name: 'Nur ausgewählte' }));
  expect(hasBox('Nachttisch')).toBeTruthy();
  expect(hasBox('Stehlampe')).toBeNull();
  await fireEvent.click(within(dialog()).getByRole('checkbox', { name: 'Nur ausgewählte' }));
  await fireEvent.input(within(dialog()).getByRole('searchbox'), { target: { value: 'bad' } }); // the room
  expect(hasBox('Nachttisch')).toBeTruthy();
  expect(hasBox('Stehlampe')).toBeNull();
});

test('editing a mixed group of a light and a switch shows both kinds and loses no member', async () => {
  render(Page);
  const rows = await screen.findAllByRole('button', { name: 'Bearbeiten' });
  const row = screen.getByRole('cell', { name: 'Wohnzimmer' }).closest('tr') as HTMLElement;
  await fireEvent.click(within(row).getByRole('button', { name: 'Bearbeiten' }));
  expect(rows.length).toBe(2);
  // opens at the members; the kind is only a badge
  expect(within(dialog()).getByText('Lichter & Schalter')).toBeTruthy();
  expect(within(dialog()).getByText('lässt sich nach dem Anlegen nicht ändern')).toBeTruthy();
  expect(within(dialog()).queryByRole('radio')).toBeNull();
  expect(box('Stehlampe').checked).toBe(true);
  expect(box('Leiste · Dose 2').checked).toBe(true);
  expect(box('Leiste · Dose 1').checked).toBe(false);
  expect(hasBox('Fenster')).toBeNull();
  expect(hasBox('Wohnzimmer')).toBeNull(); // not the group itself
  expect(within(dialog()).queryByRole('button', { name: 'Zurück' })).toBeNull();
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'PATCH')?.body).toEqual({ name: 'Wohnzimmer', area_id: null, display_type: '', member_ids: ['c-lamp', 'c-s2'] }));
});

test('a window and door group: contacts only, "Auf Dashboards anzeigen als" offers automatic, window and door', async () => {
  await create();
  await toMembers('Fenster & Türen', 'Fenster');
  expect(hasBox('Fenster')).toBeTruthy(); // "Fenster Küche" without its room
  expect(hasBox('Haustür')).toBeTruthy();
  expect(hasBox('Fenster unten')).toBeTruthy(); // a contact group
  expect(hasBox('Stehlampe')).toBeNull();
  expect(dialog().textContent).not.toContain('Bewegungsmelder');
  expect(within(dialog()).getByRole('searchbox', { name: 'Fenster & Türen suchen …' })).toBeTruthy();
  const display = within(dialog()).getByLabelText('Auf Dashboards anzeigen als') as HTMLSelectElement;
  expect([...display.options].map((o) => o.value)).toEqual(['', 'window', 'door']);
  expect(within(dialog()).getByText(/lässt sich nicht schalten/)).toBeTruthy();
  await fireEvent.click(box('Fenster'));
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ name: 'Fenster', display_type: '', member_ids: ['c-win'] }));
});

test('an error of the core stays in the dialog, readable', async () => {
  patchResponse = () => json({ error: { code: 'group_cycle', message: 'x' } }, 400);
  render(Page);
  await screen.findAllByRole('button', { name: 'Bearbeiten' });
  const row = screen.getByRole('cell', { name: 'Wohnzimmer' }).closest('tr') as HTMLElement;
  await fireEvent.click(within(row).getByRole('button', { name: 'Bearbeiten' }));
  await fireEvent.click(within(dialog()).getByRole('button', { name: 'Speichern' }));
  expect((await within(dialog()).findByRole('alert')).textContent).toContain('darf sich nicht');
});

test('the page belongs to Automatisierung: no tab row of "Geräte & Dienste"', async () => {
  render(Page);
  await screen.findByRole('heading', { level: 1, name: 'Gruppen' });
  expect(screen.queryByRole('navigation')).toBeNull();
  expect(screen.queryByRole('link', { name: 'Integrationen' })).toBeNull();
});
