import type { Capability, Device } from '$lib/devices';

/** Test fixtures: the desk of the user (ESPHome) and variants of it. Not used by the app. */

let n = 0;
export function cap(
  type: string,
  display_type: string,
  key: string,
  name: string,
  reported: unknown,
  commands: string[] = [],
  attributes: Record<string, unknown> = {},
  over: Partial<Capability> = {}
): Capability {
  return {
    id: `cap-${++n}-${key}`,
    device_id: 'desk-dev',
    key,
    name,
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes,
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands,
    ...over
  };
}

const cm = (extra: Record<string, unknown> = {}) => ({ unit: 'cm', ...extra });
const bounds = { min: 72, max: 122, step: 0.5 };

/** The desk as it reports itself: cover (desk), height sensor, target height, two stored positions and the rest. */
export function userDesk(): Capability[] {
  return [
    cap('cover', 'desk', 'cover', 'Schreibtisch', { operation: 'idle', position: 100 }, ['open', 'close', 'stop', 'set_position']),
    cap('sensor', 'generic', 'tisch_position', 'Tisch Position', { value: 72 }, [], cm()),
    cap('number', 'generic', 'tisch_zielposition', 'Tisch Zielposition', { value: 72 }, ['set_value'], cm(bounds)),
    cap('number', 'generic', 'preset_1_position', 'Preset 1 Position', { value: 72 }, ['set_value'], cm(bounds)),
    cap('number', 'generic', 'preset_2_position', 'Preset 2 Position', { value: 121.5 }, ['set_value'], cm(bounds)),
    cap('binary_sensor', 'generic', 'taster_hoch', 'Taster Hoch', { on: false }),
    cap('binary_sensor', 'generic', 'taster_runter', 'Taster Runter', { on: false }),
    cap('binary_sensor', 'generic', 'taster_preset_1', 'Taster Preset 1', { on: false }),
    cap('binary_sensor', 'generic', 'taster_preset_2', 'Taster Preset 2', { on: false }),
    cap('button', 'generic', 'position_null', 'Position auf 0 setzen', {}, ['press']),
    cap('sensor', 'generic', 'tisch_motorstrom', 'Tisch Motorstrom', { value: 0.1 }, [], { unit: 'A' }),
    cap('sensor', 'generic', 'hall_h_1', 'Hall H-1 Impulse', { value: 120 }),
    cap('sensor', 'generic', 'hall_h_2', 'Hall H-2 Impulse', { value: 118 })
  ];
}

export function deviceOf(caps: Capability[], name = 'Schreibtisch'): Device {
  return { id: 'desk-dev', name, area: null, manufacturer: '', model: '', category: 'desk', is_group: false, capabilities: caps } as unknown as Device;
}
