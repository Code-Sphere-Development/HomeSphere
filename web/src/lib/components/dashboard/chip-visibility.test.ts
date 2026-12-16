// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, waitFor } from '@testing-library/svelte';
import type { SubWidget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { states as wsStates } from '$lib/ws';
import type { Writable } from 'svelte/store';

const states = wsStates as unknown as Writable<Map<string, unknown>>;
import Subheader from './Subheader.svelte';

const watched = vi.hoisted(() => ({ ids: [] as string[] }));
// The live states: a store the tests can write to.
vi.mock('$lib/ws', async () => {
  const { writable } = await import('svelte/store');
  return { states: writable(new Map()), subscribe: () => {}, unsubscribe: () => {} };
});
vi.mock('$lib/live', () => ({
  createCapabilityWatcher: () => ({
    set: (ids: string[]) => (watched.ids = [...ids].sort()),
    stop: () => (watched.ids = [])
  })
}));

/** The timer helper of the core: a select (idle, active, paused) reporting option, duration, remaining and finishes_at. */
function timer(id: string, option: 'idle' | 'active' | 'paused', over: Partial<Capability> = {}): Capability {
  const reported =
    option === 'active'
      ? { option, duration: 5400, remaining: 5000, finishes_at: new Date(Date.now() + 5_000_000).toISOString() }
      : { option, duration: 5400, remaining: option === 'paused' ? 3000 : 0 };
  return {
    id,
    device_id: `d-${id}`,
    key: 'timer',
    name: 'Waschmaschine',
    type: 'select',
    display_type: 'select',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: { options: ['idle', 'active', 'paused'] },
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}

const dev = (c: Capability): Device => ({ id: c.device_id, name: 'Timer: Waschmaschine', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] });
const running = { capability_id: 't1', op: 'eq' as const, value: 'active' };
const chip = (id: string, extra: Partial<SubWidget> = {}): SubWidget => ({ id, type: 'info_timer', capability_id: 't1', ...extra });

beforeEach(() => {
  locale.set('de');
  watched.ids = [];
  states.set(new Map());
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404 })));
});
afterEach(() => vi.unstubAllGlobals());

const live = (id: string, option: string) =>
  states.update((m) =>
    new Map(m).set(id, { availability: 'available', reported: { option, remaining: 100, finishes_at: new Date(Date.now() + 100_000).toISOString() }, desired: null, pending: false } as never)
  );

test('a chip with a condition shows only while the timer runs, live', async () => {
  const { container } = render(Subheader, { subheader: [chip('c1', { visible_if: running }), { id: 'c2', type: 'info_health' }], devices: [dev(timer('t1', 'idle'))] });
  expect(container.querySelector('[data-widget="c1"]')).toBeNull();
  expect(container.querySelector('[data-widget="c2"]')).not.toBeNull();
  live('t1', 'active');
  await waitFor(() => expect(container.querySelector('[data-widget="c1"]')).not.toBeNull());
  live('t1', 'paused'); // paused is not running
  await waitFor(() => expect(container.querySelector('[data-widget="c1"]')).toBeNull());
});

test('"not ready" keeps the chip while the timer runs or is paused', async () => {
  const { container } = render(Subheader, { subheader: [chip('c1', { visible_if: { capability_id: 't1', op: 'ne', value: 'idle' } })], devices: [dev(timer('t1', 'paused'))] });
  expect(container.querySelector('[data-widget="c1"]')).not.toBeNull();
  live('t1', 'idle');
  await waitFor(() => expect(container.querySelector('[data-widget="c1"]')).toBeNull());
});

test('the conditions are watched live, also while their chip is hidden', () => {
  render(Subheader, { subheader: [chip('c1', { capability_id: undefined, type: 'info_health', visible_if: running })], devices: [dev(timer('t1', 'idle'))] });
  expect(watched.ids).toContain('t1');
});

test('with every chip hidden the whole row goes', () => {
  const { container } = render(Subheader, { subheader: [chip('c1', { visible_if: running })], devices: [dev(timer('t1', 'idle'))] });
  expect(container.querySelector('.subheader')).toBeNull();
});

test('a condition on a capability the viewer does not get hides the chip', () => {
  const { container } = render(Subheader, {
    subheader: [{ id: 'c1', type: 'info_health', visible_if: { capability_id: 'gone', op: 'ne', value: 'x' } }],
    devices: []
  });
  expect(container.querySelector('[data-widget="c1"]')).toBeNull();
});

test('chips without a condition are unaffected', () => {
  const { container } = render(Subheader, { subheader: [{ id: 'c1', type: 'info_health' }], devices: [] });
  expect(container.querySelector('[data-widget="c1"]')).not.toBeNull();
});
