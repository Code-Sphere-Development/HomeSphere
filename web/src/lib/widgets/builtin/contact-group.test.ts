import { expect, test } from 'vitest';
import type { Capability } from '$lib/devices';
import { describe, primaryAction } from './describe';

const tr = (k: string, p?: Record<string, string | number>) =>
  ({
    'binary.window.on': 'offen',
    'binary.window.off': 'geschlossen',
    'controls.group_open_count': `${p?.on} von ${p?.total} offen`
  })[k] ?? k;

const contactGroup = (reported: unknown): Capability =>
  ({
    id: 'g1',
    device_id: 'gd',
    key: 'group',
    name: 'Fenster',
    type: 'binary_sensor',
    display_type: 'window',
    attributes: { display_hint: 'window' },
    level: 'view',
    commands: [],
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false }
  }) as unknown as Capability;

test('contact group: "Geschlossen" or "n von m offen", never switchable', () => {
  const closed = contactGroup({ on: false, on_count: 0, member_count: 5 });
  expect(describe(closed, closed.state, tr, true)).toEqual({ text: 'Geschlossen', active: false });
  const open = contactGroup({ on: true, on_count: 2, member_count: 5 });
  expect(describe(open, open.state, tr, true)).toEqual({ text: '2 von 5 offen', active: true });
  // no command is offered, so a tap opens the details instead
  expect(primaryAction(open, open.state, true)).toBeNull();
});
