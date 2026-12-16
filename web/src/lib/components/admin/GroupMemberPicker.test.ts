// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { MemberDevice, MemberKind } from '$lib/admin/groupmembers';
import GroupMemberPicker from './GroupMemberPicker.svelte';

const dev = (id: string, name: string, area: string | null, cid: string, integration = 'Zigbee'): MemberDevice => ({
  id,
  name,
  area_id: area,
  area_name: area ?? '',
  is_group: false,
  integration,
  options: [{ id: cid, name: '', type: 'light' }]
});
const choices = [
  dev('d1', 'Stehlampe Wohnzimmer', 'Wohnzimmer', 'c1'),
  dev('d2', 'Deckenlampe', 'Wohnzimmer', 'c2', 'Tuya'),
  dev('d3', 'Spiegel', 'Bad', 'c3'),
  { ...dev('g1', 'Alle unten', null, 'gc1', ''), is_group: true, options: [{ id: 'gc1', name: '', type: 'light', members: 2 }] },
  { ...dev('d4', 'Steckdose', 'Bad', 'c4'), options: [{ id: 'c4', name: '', type: 'switch' }] }
];

beforeEach(() => {
  cleanup();
  locale.set('de');
});

const open = (selected: string[], kinds: MemberKind[] = ['light']) => render(GroupMemberPicker, { choices, kinds, selected });
const box = (name: string | RegExp) => screen.getByRole('checkbox', { name }) as HTMLInputElement;

test('only the entries of the kind are listed, with a count and a search for that kind', () => {
  open([]);
  expect(screen.getByRole('searchbox', { name: 'Lichter suchen …' })).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: 'Steckdose' })).toBeNull();
  expect(screen.getByText('4 Lichter in 3 Räumen')).toBeTruthy();
});

test('second line: integration, for a group its member count; the name loses its room', () => {
  open([]);
  expect(screen.getByTitle('Stehlampe Wohnzimmer').textContent).toBe('Stehlampe');
  expect(screen.getAllByText('Zigbee').length).toBeGreaterThan(0);
  expect(screen.getByText('Tuya')).toBeTruthy();
  expect(screen.getByText('Gruppe · 2 Mitglieder')).toBeTruthy();
});

test('search finds devices and rooms, keeps the focus and reports the hits', async () => {
  open([]);
  const search = screen.getByRole('searchbox');
  search.focus();
  await fireEvent.input(search, { target: { value: 'spiegel' } });
  expect(box('Spiegel')).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: 'Deckenlampe' })).toBeNull();
  expect(screen.getByText('1 Licht in 1 Raum')).toBeTruthy();
  expect(document.activeElement).toBe(search);
  await fireEvent.input(search, { target: { value: 'wohnzimmer' } }); // the room name
  expect(box('Deckenlampe')).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: 'Spiegel' })).toBeNull();
  await fireEvent.input(search, { target: { value: 'nichts' } });
  expect(screen.getByText('Keine Treffer')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter zurücksetzen' }));
  expect(box('Spiegel')).toBeTruthy();
});

test('the room checkbox selects all visible entries of the room and is half checked in between', async () => {
  open([]);
  const room = () => screen.getByRole('checkbox', { name: 'Alle Lichter in Wohnzimmer' }) as HTMLInputElement;
  expect(room().checked).toBe(false);
  await fireEvent.click(box('Deckenlampe'));
  expect(room().checked).toBe(false);
  expect(room().indeterminate).toBe(true);
  expect(screen.getByText('1 von 2')).toBeTruthy();
  await fireEvent.click(room());
  expect(box('Stehlampe').checked).toBe(true);
  expect(room().checked).toBe(true);
  expect(room().indeterminate).toBe(false);
  await fireEvent.click(room());
  expect(box('Stehlampe').checked).toBe(false);
  expect(box('Deckenlampe').checked).toBe(false);
});

test('the room checkbox acts on the visible entries only; a room is a group with a name', async () => {
  open([]);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'decken' } });
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Alle Lichter in Wohnzimmer' }));
  expect(box('Deckenlampe').checked).toBe(true);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: '' } });
  expect(box('Stehlampe').checked).toBe(false);
  const group = screen.getByRole('group', { name: 'Wohnzimmer' });
  expect(within(group).getAllByRole('checkbox')).toHaveLength(3);
});

test('"Nur ausgewählte" shows the selection only', async () => {
  open(['c3']);
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Nur ausgewählte' }));
  expect(box('Spiegel')).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: 'Deckenlampe' })).toBeNull();
});

test('a group of lights and switches lists both and says so', () => {
  open([], ['light', 'switch']);
  expect(screen.getByRole('searchbox', { name: 'Lichter & Schalter suchen …' })).toBeTruthy();
  expect(box('Steckdose')).toBeTruthy();
  expect(box('Spiegel')).toBeTruthy();
});

test('Enter in the search field does not submit the form', () => {
  open([]);
  const ev = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
  screen.getByRole('searchbox').dispatchEvent(ev);
  expect(ev.defaultPrevented).toBe(true);
});
