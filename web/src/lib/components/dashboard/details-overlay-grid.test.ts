// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { LayoutTab } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import Grid from './Grid.svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => ({ goto: nav.goto }));

const cap: Capability = {
  id: 'a',
  device_id: 'dev-1',
  key: 'main',
  name: '',
  type: 'switch',
  display_type: 'switch',
  security_relevant: false,
  require_pin: false,
  confirms_state: true,
  attributes: {},
  level: 'control',
  state: { availability: 'available', reported: { on: false }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands: ['turn_on', 'turn_off', 'toggle']
};
const device: Device = { id: 'dev-1', name: 'Stehlampe', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [cap] };
const tab: LayoutTab = {
  id: 'main',
  subheader: [],
  sections: [{ id: 's1', title: 'Wohnzimmer', area_id: 'a1', collapsible: true, widgets: [{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }] }]
};

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  nav.goto.mockReset();
  session.set({ loaded: true, state: { user: { is_admin: true } } as never });
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })));
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test('Gerätelink im Detail-Dialog: schließt und navigiert zu /admin/devices/<id>', async () => {
  const errors: unknown[] = [];
  const onError = (e: ErrorEvent) => errors.push(e.error);
  window.addEventListener('error', onError);
  render(Grid, { tab, formFactor: 'phone', devices: [device], dashboardId: 'dash' });
  await fireEvent.click(screen.getByRole('button', { name: 'Details zu Stehlampe' }));
  await fireEvent.click(screen.getByRole('link', { name: 'Gerät öffnen: Stehlampe' }));
  await waitFor(() => expect(nav.goto).toHaveBeenCalledTimes(1));
  window.removeEventListener('error', onError);
  expect(nav.goto).toHaveBeenCalledWith('/admin/devices/dev-1');
  expect(errors).toEqual([]);
  expect(screen.queryByRole('dialog')).toBeNull();
});
