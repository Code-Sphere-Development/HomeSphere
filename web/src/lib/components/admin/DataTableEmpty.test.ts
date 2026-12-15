// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Component } from 'svelte';
import DataTableGeneric from './DataTable.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

// The component is generic in its row type; the tests use plain objects.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const DataTable = DataTableGeneric as unknown as Component<any>;

interface Row {
  id: string;
  name: string;
}
const rows: Row[] = [
  { id: 'a', name: 'Küche' },
  { id: 'b', name: 'Bad' },
  { id: 'c', name: 'Flur' }
];
const base = { columns: [{ key: 'name', label: 'Name', sortable: true }], rows, rowKey: (r: Row) => r.id, caption: 'Test', defaultSort: { key: 'name', dir: 'asc' } };

beforeEach(() => locale.set('de'));

test('without any row an explained empty state replaces the table (no empty table head, no search box)', () => {
  render(DataTable, { ...base, rows: [], searchable: true, emptyTitle: 'Noch keine Orte', empty: 'Lege oben einen an.' });
  expect(screen.getByText('Noch keine Orte')).toBeTruthy();
  expect(screen.getByText('Lege oben einen an.')).toBeTruthy();
  expect(screen.queryByRole('table')).toBeNull();
  expect(screen.queryByRole('searchbox')).toBeNull();
});

test('a search without hits says "Keine Treffer" and the button resets it', async () => {
  render(DataTable, { ...base, searchable: true });
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'zzz' } });
  expect(screen.getByText('Keine Treffer')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter zurücksetzen' }));
  expect(screen.queryByText('Keine Treffer')).toBeNull();
  expect(screen.getAllByRole('row')).toHaveLength(4);
});

test('rows filtered away by the caller are "Keine Treffer", too, and the reset goes to the caller', async () => {
  const onreset = vi.fn();
  render(DataTable, { ...base, rows: [], filtered: true, onreset });
  expect(screen.getByText('Keine Treffer')).toBeTruthy();
  expect(screen.queryByText('Noch keine Einträge')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Filter zurücksetzen' }));
  expect(onreset).toHaveBeenCalled();
});
