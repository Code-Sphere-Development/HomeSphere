// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import { DETAIL_HISTORY_CONTEXT } from '$lib/widgets/detail-history';
import DetailsOverlay from './DetailsOverlay.svelte';

const hist = vi.hoisted(() => ({ cachedHistory: vi.fn() }));
vi.mock('$lib/widgets/history-cache', () => ({ cachedHistory: hist.cachedHistory, clearHistoryCache: () => {} }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$lib/ws', async () => {
  const { readable } = await import('svelte/store');
  return { states: readable(new Map()) };
});

const sensor = {
  id: 'c1',
  device_id: 'd1',
  key: 'temp',
  name: 'Temperatur',
  type: 'sensor',
  display_type: 'temperature',
  security_relevant: false,
  require_pin: false,
  confirms_state: false,
  attributes: {},
  level: 'view',
  state: { availability: 'available', reported: { value: 23.4, unit: '°C' }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands: []
} as Capability;
const device: Device = { id: 'd1', name: 'Klimasensor', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [sensor] };
const points = [1, 2, 3].map((v, i) => ({ ts: new Date(Date.UTC(2026, 11, 15, i)).toISOString(), availability: 'available', reported: { value: v } }));

beforeEach(() => {
  locale.set('de');
  session.set({ loaded: true, state: { user: { is_admin: false } } as never });
  hist.cachedHistory.mockReset();
  hist.cachedHistory.mockResolvedValue(points);
});
afterEach(cleanup);

test('ohne Dashboard-Angabe (generierte Dashboards, Standard) zeigt der Sensor-Dialog den Verlauf', async () => {
  render(DetailsOverlay, { cap: sensor, device, onclose: () => {} });
  expect(await screen.findByTestId('sensor-history')).toBeTruthy();
});

test('Dashboard sagt „an“: Verlauf', async () => {
  render(DetailsOverlay, { props: { cap: sensor, device, onclose: () => {} }, context: new Map([[DETAIL_HISTORY_CONTEXT, () => true]]) });
  expect(await screen.findByTestId('sensor-history')).toBeTruthy();
});

test('Dashboard sagt „aus“ (Widget-Option): nur der Wert, keine Abfrage', () => {
  render(DetailsOverlay, { props: { cap: sensor, device, onclose: () => {} }, context: new Map([[DETAIL_HISTORY_CONTEXT, (id: string) => id !== 'c1']]) });
  expect(screen.getByText('23,4 °C')).toBeTruthy();
  expect(hist.cachedHistory).not.toHaveBeenCalled();
  expect(screen.queryByTestId('sensor-history')).toBeNull();
});
