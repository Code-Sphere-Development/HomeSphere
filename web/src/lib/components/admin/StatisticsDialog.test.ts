// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { AdminCapability } from '$lib/admin/types';
import StatisticsDialog from './StatisticsDialog.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const cap = { id: 'c1', name: 'Temperatur', type: 'sensor' } as AdminCapability;

test('min/mean/max per period, newest first; the range switches the period', async () => {
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(url);
      const stats = [
        { start: '2026-11-27T09:00:00Z', min: 19, max: 21.04, mean: 20, covered_seconds: 3600, on_seconds: null, on_count: null },
        { start: '2026-11-27T10:00:00Z', min: 21, max: 23, mean: 22.26, covered_seconds: 3600, on_seconds: null, on_count: null }
      ];
      return new Response(JSON.stringify({ statistics: stats }), { status: 200 });
    })
  );
  render(StatisticsDialog, { cap, unit: '°C', onclose: () => {} });
  const dialog = await screen.findByRole('dialog');
  await waitFor(() => expect(within(dialog).getAllByRole('row')).toHaveLength(3));
  const cells = within(dialog).getAllByRole('row')[1].querySelectorAll('td');
  expect([...cells].slice(1).map((c) => c.textContent)).toEqual(['21 °C', '22,3 °C', '23 °C']);
  expect(within(dialog).queryByText('Eingeschaltet')).toBeNull();
  expect(urls[0]).toContain('period=hour');
  await fireEvent.click(within(dialog).getByRole('button', { name: '12 Monate' }));
  await waitFor(() => expect(urls.at(-1)).toContain('period=month'));
});

test('a counter (kWh) shows its use per period', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      const stats = [{ start: '2026-11-26T00:00:00Z', min: 1200.5, max: 1207, mean: 1203, covered_seconds: 86400, on_seconds: null, on_count: null }];
      return new Response(JSON.stringify({ statistics: stats }), { status: 200 });
    })
  );
  render(StatisticsDialog, { cap: { ...cap, name: 'Zähler' }, unit: 'kWh', onclose: () => {} });
  const dialog = await screen.findByRole('dialog');
  await waitFor(() => expect(within(dialog).getByRole('columnheader', { name: 'Verbrauch' })).toBeTruthy());
  expect(within(dialog).getAllByRole('row')[1].querySelectorAll('td')[1].textContent).toBe('6,5 kWh');
});

test('a counter uses the increase (correct across a reset) when it is there', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      const stats = [{ start: '2026-11-26T00:00:00Z', min: 1, max: 104, mean: 50, increase: 7, covered_seconds: 86400, on_seconds: null, on_count: null }];
      return new Response(JSON.stringify({ statistics: stats }), { status: 200 });
    })
  );
  render(StatisticsDialog, { cap: { ...cap, name: 'Zähler' }, unit: 'kWh', onclose: () => {} });
  const dialog = await screen.findByRole('dialog');
  await waitFor(() => expect(within(dialog).getAllByRole('row')[1].querySelectorAll('td')[1].textContent).toBe('7 kWh'));
});
