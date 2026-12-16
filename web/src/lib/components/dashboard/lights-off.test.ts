// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import type { LayoutTab, Widget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { lightsOffNotice, planLightsOff, showNotice } from '$lib/lights-off';
import Grid from './Grid.svelte';
import LightsOffNotice from './LightsOffNotice.svelte';
import Subheader from './Subheader.svelte';

vi.mock('$lib/live', () => ({ createCapabilityWatcher: () => ({ set: () => {}, stop: () => {} }) }));

function cap(id: string, over: Partial<Capability> & { on?: boolean } = {}): Capability {
  const { on = true, ...rest } = over;
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type: 'light',
    display_type: 'light',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: { on }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off'],
    ...rest
  };
}

const area = { id: 'a1', name: 'Wohnzimmer', position: 0 };
function dev(c: Capability, over: Partial<Device> = {}): Device {
  return { id: c.device_id, name: `Lampe ${c.id}`, area, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c], ...over };
}

function tabOf(widgets: Widget[], over: Partial<LayoutTab['sections'][number]> = {}): LayoutTab {
  return { id: 'main', subheader: [], sections: [{ id: 's1', title: 'Wohnzimmer', area_id: 'a1', collapsible: false, action: 'lights_off', widgets, ...over }] };
}
const lights = (...ids: string[]): Widget[] => ids.map((id, i) => ({ id: `w${i}`, type: 'light', x: i * 2, y: 0, w: 2, h: 1, capability_id: id }));

let fetchMock: ReturnType<typeof vi.fn>;
/** The (capability, command) pairs sent so far. */
const sent = () => fetchMock.mock.calls.map(([url, init]) => `${String(url).match(/capabilities\/([^/]+)\/command/)?.[1]}:${JSON.parse(init.body).name}`);

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  showNotice(null);
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  showNotice(null);
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const bound = (c: Capability, d = dev(c)) => ({ cap: c, device: d });
const stateOf = (cs: Capability[]) => (id: string) => cs.find((c) => c.id === id)?.state;

test('plan: only lights that are on and controllable; groups cover their members; PIN lights are left out and counted', () => {
  const g = cap('g', { members: ['m1', 'm2'] });
  const m1 = cap('m1');
  const m2 = cap('m2', { on: false });
  const solo = cap('solo');
  const off = cap('off', { on: false });
  const viewOnly = cap('v', { level: 'view' });
  const pin = cap('pin', { require_pin: true });
  const lock = cap('lock', { security_relevant: true });
  const plug = cap('plug', { type: 'switch', display_type: 'outlet' });
  const gone = cap('gone', { state: { ...cap('x').state, availability: 'unavailable' } });
  const all = [g, m1, m2, solo, off, viewOnly, pin, lock, plug, gone];
  const plan = planLightsOff(all.map((c) => bound(c)), stateOf(all));
  expect(plan.send.map((b) => b.cap.id)).toEqual(['g', 'solo']);
  expect(plan.gated).toBe(2);
});

test('plan: a member is sent on its own when its group is not sent', () => {
  const g = cap('g', { members: ['m1'], on: false });
  const m1 = cap('m1');
  const all = [g, m1];
  expect(planLightsOff(all.map((c) => bound(c)), stateOf(all)).send.map((b) => b.cap.id)).toEqual(['m1']);
});

test('room button switches off only the lit, controllable lights of its section; a group and its member are not sent twice', async () => {
  const g = cap('g', { members: ['m1'] });
  const m1 = cap('m1');
  const l2 = cap('l2');
  const l3 = cap('l3', { on: false });
  const pin = cap('pin', { require_pin: true });
  const devices = [dev(g, { is_group: true }), dev(m1), dev(l2), dev(l3), dev(pin)];
  render(Grid, { tab: tabOf(lights('g', 'm1', 'l2', 'l3', 'pin')), formFactor: 'desktop', devices, dashboardId: 'x' });
  const btn = screen.getByRole('button', { name: 'Alle Lichter in Wohnzimmer ausschalten' });
  expect(btn).toHaveProperty('disabled', false);
  await fireEvent.click(btn);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent().sort()).toEqual(['g:turn_off', 'l2:turn_off']);
  // The notice says what happened, also that a PIN light stayed on.
  await waitFor(() => expect(get(lightsOffNotice)?.text).toBe('2 Lichter ausgeschaltet. 1 Licht braucht Bestätigung oder PIN und bleibt an'));
});

test('room button is disabled (but present) when nothing is on', () => {
  const l = cap('l', { on: false });
  render(Grid, { tab: tabOf(lights('l')), formFactor: 'desktop', devices: [dev(l)], dashboardId: 'x' });
  expect(screen.getByRole('button', { name: 'Alle Lichter in Wohnzimmer ausschalten' })).toHaveProperty('disabled', true);
});

test('no button for a viewer who may control no light, in a kiosk (controls off) and for sections without the action', () => {
  const view = cap('l', { level: 'view' });
  const { unmount } = render(Grid, { tab: tabOf(lights('l')), formFactor: 'desktop', devices: [dev(view)], dashboardId: 'x' });
  expect(screen.queryByRole('button', { name: /ausschalten/ })).toBeNull();
  unmount();
  const ctl = cap('c');
  const r2 = render(Grid, { tab: tabOf(lights('c')), formFactor: 'desktop', devices: [dev(ctl)], dashboardId: 'x', controls: false });
  expect(screen.queryByRole('button', { name: /ausschalten/ })).toBeNull();
  r2.unmount();
  render(Grid, { tab: tabOf(lights('c'), { action: undefined }), formFactor: 'desktop', devices: [dev(ctl)], dashboardId: 'x' });
  expect(screen.queryByRole('button', { name: /ausschalten/ })).toBeNull();
});

test('while editing the button is inactive', () => {
  const l = cap('l');
  render(Grid, { tab: tabOf(lights('l')), formFactor: 'desktop', devices: [dev(l)], dashboardId: 'x', editing: true });
  expect(screen.getByRole('button', { name: 'Alle Lichter in Wohnzimmer ausschalten' })).toHaveProperty('disabled', true);
});

test('partial success is reported, a failed light does not stop the rest, undo turns on exactly the ones that went off', async () => {
  const a = cap('a');
  const b = cap('b');
  const c = cap('c');
  fetchMock.mockImplementation(async (url: string) => {
    if (String(url).includes('/b/')) return new Response(JSON.stringify({ error: { code: 'unavailable', message: 'x' } }), { status: 502, headers: { 'Content-Type': 'application/json' } });
    return new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  });
  render(Grid, { tab: tabOf(lights('a', 'b', 'c')), formFactor: 'desktop', devices: [dev(a), dev(b), dev(c)], dashboardId: 'x' });
  render(LightsOffNotice);
  await fireEvent.click(screen.getByRole('button', { name: 'Alle Lichter in Wohnzimmer ausschalten' }));
  const note = await screen.findByText('2 von 3 ausgeschaltet, 1 nicht erreichbar');
  expect(note.closest('[role="status"]')).not.toBeNull();
  expect(sent().sort()).toEqual(['a:turn_off', 'b:turn_off', 'c:turn_off']);
  fetchMock.mockClear();
  await fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent().sort()).toEqual(['a:turn_on', 'c:turn_on']);
  await screen.findByText('2 Lichter wieder eingeschaltet');
  expect(screen.queryByRole('button', { name: 'Rückgängig' })).toBeNull();
});

test('the notice (and its undo) goes away after 8 seconds', async () => {
  vi.useFakeTimers();
  showNotice({ text: '1 Licht ausgeschaltet', undo: () => {} });
  expect(get(lightsOffNotice)).not.toBeNull();
  vi.advanceTimersByTime(7900);
  expect(get(lightsOffNotice)).not.toBeNull();
  vi.advanceTimersByTime(200);
  expect(get(lightsOffNotice)).toBeNull();
});

test('"Alle aus" chip switches off every lit light in all rooms, no groups, nothing else', async () => {
  const l1 = cap('l1');
  const l2 = cap('l2');
  const l3 = cap('l3', { on: false });
  const g = cap('g', { members: ['l1', 'l2'] });
  const plug = cap('plug', { type: 'switch', display_type: 'outlet' });
  const devices = [dev(l1), dev(l2, { }), dev(l3), dev(g, { is_group: true }), dev(plug)];
  render(Subheader, { subheader: [{ id: 'i1', type: 'lights_off' }], devices });
  const btn = screen.getByRole('button', { name: 'Alle Lichter ausschalten' });
  expect(btn.textContent).toContain('Alle aus');
  await fireEvent.click(btn);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent().sort()).toEqual(['l1:turn_off', 'l2:turn_off']);
});

test('"Alle aus" chip: disabled without a lit light, absent in a kiosk or without control', () => {
  const off = cap('l', { on: false });
  const { unmount } = render(Subheader, { subheader: [{ id: 'i1', type: 'lights_off' }], devices: [dev(off)] });
  expect(screen.getByRole('button', { name: 'Alle Lichter ausschalten' })).toHaveProperty('disabled', true);
  unmount();
  const on = cap('l2');
  const r2 = render(Subheader, { subheader: [{ id: 'i1', type: 'lights_off' }], devices: [dev(on)], controls: false });
  expect(screen.queryByRole('button', { name: 'Alle Lichter ausschalten' })).toBeNull();
  r2.unmount();
  render(Subheader, { subheader: [{ id: 'i1', type: 'lights_off' }], devices: [dev(cap('l3', { level: 'view' }))] });
  expect(screen.queryByRole('button', { name: 'Alle Lichter ausschalten' })).toBeNull();
});

test('commands are sent a few at a time, not all at once', async () => {
  const caps = Array.from({ length: 12 }, (_, i) => cap(`l${i}`));
  let running = 0;
  let peak = 0;
  fetchMock.mockImplementation(async () => {
    running++;
    peak = Math.max(peak, running);
    await new Promise((r) => setTimeout(r, 5));
    running--;
    return new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  });
  render(Subheader, { subheader: [{ id: 'i1', type: 'lights_off' }], devices: caps.map((c) => dev(c)) });
  await fireEvent.click(screen.getByRole('button', { name: 'Alle Lichter ausschalten' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(12));
  expect(peak).toBeLessThanOrEqual(4);
});
