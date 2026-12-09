// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { MemberDevice } from '$lib/admin/groupmembers';
import GroupMemberPicker from './GroupMemberPicker.svelte';

const dev = (id: string, name: string, area: string | null, cid: string): MemberDevice => ({
  id,
  name,
  area_id: area,
  area_name: area ? area.toUpperCase() : '',
  is_group: false,
  options: [{ id: cid, name: '', type: 'light' }]
});
const choices = [dev('d1', 'Stehlampe', 'wz', 'c1'), dev('d2', 'Deckenlampe', 'wz', 'c2'), dev('d3', 'Spiegel', 'bad', 'c3')];

beforeEach(() => {
  cleanup();
  locale.set('de');
});

const open = (selected: string[]) => render(GroupMemberPicker, { choices, selected, areas: [], floors: [] });

test('search filters the list and reports the hits', async () => {
  open([]);
  expect(screen.getAllByRole('checkbox')).toHaveLength(4); // three devices + "only selected"
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'spiegel' } });
  expect(screen.getByLabelText('Spiegel')).toBeTruthy();
  expect(screen.queryByLabelText('Stehlampe')).toBeNull();
  expect(screen.getByText('1 Treffer')).toBeTruthy();
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'nichts' } });
  expect(screen.getByText('Keine Treffer')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter zurücksetzen' }));
  expect(screen.getByLabelText('Stehlampe')).toBeTruthy();
});

test('a chip removes its member, an unknown id stays removable', async () => {
  open(['c1', 'gone']);
  expect(screen.getByText('Ausgewählt (2)')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Unbekannt (gone) entfernen' })).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Stehlampe entfernen' }));
  expect(screen.queryByRole('button', { name: 'Stehlampe entfernen' })).toBeNull();
  expect(screen.getByText('Ausgewählt (1)')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Alle entfernen' }));
  expect(screen.getByText('Ausgewählt (0)')).toBeTruthy();
});

test('"Alle wählen" of a room acts on its visible entries only', async () => {
  open([]);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'decken' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Alle in WZ wählen' }));
  expect(screen.getByText('Ausgewählt (1)')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Deckenlampe entfernen' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Alle in WZ abwählen' })).toBeTruthy();
});

test('Enter in the search field does not submit the form', () => {
  open([]);
  const ev = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
  screen.getByRole('searchbox').dispatchEvent(ev);
  expect(ev.defaultPrevented).toBe(true);
});

test('room count covers all entries of the room, even when filtered', async () => {
  open(['c1']);
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'decken' } });
  expect(screen.getByText('1 von 2 gewählt')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Alle in WZ wählen' }));
  expect(screen.getByText('2 von 2 gewählt')).toBeTruthy();
});
