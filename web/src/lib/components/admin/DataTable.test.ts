// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { locale } from '$lib/i18n';
import type { Component } from 'svelte';
import DataTableGeneric from './DataTable.svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);

// The component is generic in its row type; the tests use plain objects.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const DataTable = DataTableGeneric as unknown as Component<any>;

interface Row {
  id: string;
  name: string;
  pos: number;
}
const rows: Row[] = [
  { id: 'a', name: 'Küche', pos: 2 },
  { id: 'b', name: 'Bad', pos: 3 },
  { id: 'c', name: 'Flur', pos: 1 }
];
const columns = [
  { key: 'name', label: 'Name', sortable: true },
  { key: 'pos', label: 'Position', sortable: true }
];
const base = { columns, rows, rowKey: (r: Row) => r.id, caption: 'Test' };
const names = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelector('td')!.textContent!.trim());

beforeEach(() => locale.set('de'));

test('DataTable requires defaultSort and sorts by it initially', () => {
  expect(() => render(DataTable, { ...base })).toThrow(/defaultSort/);
  expect(() => render(DataTable, { ...base, defaultSort: { key: 'nope', dir: 'asc' } })).toThrow(/defaultSort/);
});

test('initial order follows defaultSort, not the input order', () => {
  render(DataTable, { ...base, defaultSort: { key: 'pos', dir: 'asc' } });
  expect(names()).toEqual(['Flur', 'Küche', 'Bad']);
});

test('DataTable toggles sort direction on header click', async () => {
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' } });
  expect(names()).toEqual(['Bad', 'Flur', 'Küche']);
  const header = screen.getByRole('columnheader', { name: /Name/ });
  expect(header.getAttribute('aria-sort')).toBe('ascending');
  await fireEvent.click(screen.getByRole('button', { name: /Name/ }));
  expect(names()).toEqual(['Küche', 'Flur', 'Bad']);
  expect(header.getAttribute('aria-sort')).toBe('descending');
  await fireEvent.click(screen.getByRole('button', { name: /Position/ }));
  expect(names()).toEqual(['Flur', 'Küche', 'Bad']);
});

test('search filters rows; cursor pagination asks for more', async () => {
  const onmore = vi.fn();
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' }, searchable: true, hasMore: true, onmore });
  await fireEvent.input(screen.getByLabelText('Suche'), { target: { value: 'lu' } });
  expect(names()).toEqual(['Flur']);
  await fireEvent.click(screen.getByRole('button', { name: 'Mehr laden' }));
  expect(onmore).toHaveBeenCalled();
});

test('tuple sort keys compare element-wise: "Bad" stays before "Badezimmer" whatever follows', () => {
  const data = [
    { id: '1', name: 'Badezimmer', area: 'a' },
    { id: '2', name: 'Bad', area: 'z' },
    { id: '3', name: 'Bad', area: 'b' }
  ];
  render(DataTable, {
    columns: [
      { key: 'name', label: 'Name', sortable: true, sortValue: (r: { name: string; area: string }) => [r.name, r.area] },
      { key: 'area', label: 'Raum' }
    ],
    rows: data,
    rowKey: (r: { id: string }) => r.id,
    caption: 'T',
    defaultSort: { key: 'name', dir: 'asc' }
  });
  const ids = screen.getAllByRole('row').slice(1).map((r) => r.querySelectorAll('td')[1].textContent);
  expect(ids).toEqual(['b', 'z', 'a']);
});

test('a plain left click on a row opens its page; with a modifier or another button it does not', async () => {
  nav.goto.mockClear();
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' }, rowHref: (r: Row) => `/x/${r.id}` });
  const cell = screen.getByText('Bad');
  for (const init of [{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) await fireEvent.click(cell, init);
  expect(nav.goto).not.toHaveBeenCalled();
  await fireEvent.click(cell);
  expect(nav.goto).toHaveBeenCalledWith('/x/b');
});

test('a column the user cannot sort announces no sort order, even when it carries the default order', () => {
  render(DataTable, { ...base, columns: [{ key: 'name', label: 'Name', sortValue: (r: Row) => r.pos }], defaultSort: { key: 'name', dir: 'asc' } });
  expect(names()).toEqual(['Flur', 'Küche', 'Bad']);
  expect(screen.getByRole('columnheader', { name: 'Name' }).hasAttribute('aria-sort')).toBe(false);
});

test('every cell carries its column label for the phone card layout', () => {
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' } });
  const first = screen.getAllByRole('row')[1].querySelectorAll('td');
  expect([...first].map((td) => td.getAttribute('data-label'))).toEqual(['Name', 'Position']);
});

test('the phone sort bar chooses column and direction; it is absent without sortable columns', async () => {
  const { container, unmount } = render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' } });
  const bar = container.querySelector('.sortbar') as HTMLElement;
  expect(bar).toBeTruthy();
  await fireEvent.change(within(bar).getByRole('combobox'), { target: { value: 'pos' } });
  expect(names()).toEqual(['Flur', 'Küche', 'Bad']);
  await fireEvent.click(within(bar).getByRole('button', { name: 'Aufsteigend' }));
  expect(names()).toEqual(['Bad', 'Küche', 'Flur']);
  expect(within(bar).getByRole('button', { name: 'Absteigend' })).toBeTruthy();
  unmount();
  const none = render(DataTable, { ...base, columns: [{ key: 'name', label: 'Name' }], defaultSort: { key: 'name', dir: 'asc' } });
  expect(none.container.querySelector('.sortbar')).toBeNull();
});

// A page may give its own card; it shows only while the table is narrow, the other tables keep the generic card.
const card = createRawSnippet((row: () => Row) => ({ render: () => `<div class="mycard">Karte ${row().name}</div>` }));
afterEach(() => vi.restoreAllMocks());

test('a page card replaces the cells of a row while the table is narrow', () => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(390);
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' }, card });
  const rows = screen.getAllByRole('row').slice(1);
  expect(rows.map((r) => r.querySelector('.mycard')!.textContent)).toEqual(['Karte Bad', 'Karte Flur', 'Karte Küche']);
  expect(rows[0].querySelectorAll('td')).toHaveLength(1);
});

test('wide, the card is not used; without a card prop a narrow table keeps the generic cells', () => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1200);
  const wide = render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' }, card });
  expect(wide.container.querySelector('.mycard')).toBeNull();
  expect(screen.getAllByRole('row')[1].querySelectorAll('td')).toHaveLength(2);
  wide.unmount();
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(390);
  render(DataTable, { ...base, defaultSort: { key: 'name', dir: 'asc' } });
  expect(screen.getAllByRole('row')[1].querySelectorAll('td')).toHaveLength(2);
});
