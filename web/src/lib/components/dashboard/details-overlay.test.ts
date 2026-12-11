// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import DetailsOverlay from './DetailsOverlay.svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => ({ goto: nav.goto }));
vi.mock('$lib/ws', async () => {
  const { readable } = await import('svelte/store');
  return { states: readable(new Map()) };
});
vi.mock('../controls/CapabilityControl.svelte', async () => ({
  default: (await import('./details-overlay-stub.svelte')).default
}));

function cap(id: string): Capability {
  return {
    id,
    device_id: 'd 1',
    key: 'main',
    name: 'Licht',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: false, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: []
  } as Capability;
}
function dev(over: Partial<Device> = {}): Device {
  return { id: 'd 1', name: 'Lampe', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [cap('c1'), cap('c2')], ...over };
}
function setAdmin(admin: boolean) {
  session.set({ loaded: true, state: { user: { is_admin: admin } } as never });
}

beforeEach(() => {
  locale.set('de');
  nav.goto.mockReset();
});
afterEach(cleanup);

test('Admin: nur der Gerätename ist ein Link', () => {
  setAdmin(true);
  const d = dev();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  const link = screen.getByRole('link', { name: 'Gerät öffnen: Lampe' });
  expect(link.getAttribute('href')).toBe('/admin/devices/d%201');
  expect(link.textContent).toBe('Lampe');
  expect(screen.getByRole('heading').textContent?.replace(/\s+/g, ' ').trim()).toBe('Lampe · Licht');
});

test('Englischer Linktext', () => {
  setAdmin(true);
  locale.set('en');
  const d = dev();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  expect(screen.getByRole('link', { name: 'Open device: Lampe' })).toBeTruthy();
});

test('Gruppe verlinkt auf dieselbe Geräteseite', () => {
  setAdmin(true);
  const d = dev({ is_group: true });
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  expect(screen.getByRole('link').getAttribute('href')).toBe('/admin/devices/d%201');
});

test('Nicht-Admin: kein Link, Titel bleibt Text', () => {
  setAdmin(false);
  const d = dev();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  expect(screen.queryByRole('link')).toBeNull();
  expect(screen.getByRole('heading').textContent).toBe('Lampe · Licht');
});

test('Klick schließt den Dialog und navigiert', async () => {
  setAdmin(true);
  const d = dev();
  const onclose = vi.fn();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose });
  await fireEvent.click(screen.getByRole('link'));
  expect(onclose).toHaveBeenCalledTimes(1);
  expect(nav.goto).toHaveBeenCalledWith('/admin/devices/d%201');
});

test('Admin: Startfokus liegt nicht auf dem Link, sondern wie ohne Link auf dem Schließen-Button', () => {
  setAdmin(true);
  const d = dev();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  const link = screen.getByRole('link');
  expect(document.activeElement).not.toBe(link);
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Schließen' }));
  cleanup();
  setAdmin(false);
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Schließen' }));
});

test('Der Link ist per Tab erreichbar', async () => {
  setAdmin(true);
  const d = dev();
  render(DetailsOverlay, { cap: d.capabilities[0], device: d, onclose: () => {} });
  // Der Fokus startet auf dem Schließen-Button (letztes fokussierbares Element); Tab springt zum Link.
  await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Tab' });
  expect(document.activeElement).toBe(screen.getByRole('link'));
});
