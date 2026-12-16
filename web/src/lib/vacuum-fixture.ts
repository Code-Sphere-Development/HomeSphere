// Test fixture: a robot vacuum with the capabilities of the Dreame plugin (keys as in the plugin).
import type { Capability, CapabilityState, Device } from '$lib/devices';

export const state = (reported: unknown, availability = 'available'): CapabilityState =>
  ({ availability, reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false }) as CapabilityState;

export function cap(key: string, type: string, over: Partial<Capability> = {}, reported: unknown = {}): Capability {
  return {
    id: `c-${key}`,
    device_id: 'd1',
    key,
    name: key,
    type,
    display_type: type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'control',
    state: state(reported),
    commands: [],
    ...over
  } as Capability;
}

export const VACUUM_COMMANDS = ['start', 'stop', 'pause', 'return_home'];

export interface Options {
  vacuumState?: string;
  battery?: number;
  charging?: boolean;
  error?: string;
  rooms?: boolean;
  water?: boolean;
  more?: boolean;
  /** Only the vacuum itself. */
  bare?: boolean;
}

/** The capabilities of one robot, the vacuum first. */
export function robot(o: Options = {}): Capability[] {
  const vac = cap(
    'vacuum',
    'vacuum',
    {
      name: 'Saugroboter',
      commands: o.rooms ? [...VACUUM_COMMANDS, 'clean_rooms'] : VACUUM_COMMANDS,
      attributes: {
        value_labels: { cleaning: 'reinigt', docked: 'angedockt', paused: 'pausiert', error: 'Fehler', returning: 'fährt zurück', charging: 'lädt' },
        ...(o.rooms ? { rooms: [{ id: '1', name: 'Küche' }, { id: '2', name: 'Bad' }, { id: '3', name: 'Wohnzimmer' }] } : {})
      }
    },
    { state: o.vacuumState ?? 'docked' }
  );
  if (o.bare) return [vac];
  const out = [
    vac,
    cap('state', 'sensor', { name: 'Zustand' }, { value: o.vacuumState ?? 'docked' }),
    cap('battery', 'sensor', { name: 'Akku', display_type: 'battery', attributes: { unit: '%' } }, { value: o.battery ?? 80 }),
    cap('charging', 'binary_sensor', { name: 'Lädt' }, { on: o.charging ?? false }),
    cap('error', 'sensor', { name: 'Fehler', attributes: { value_labels: { no_error: 'Kein Fehler', brush: 'Hauptbürste verheddert' } } }, { value: o.error ?? 'no_error' }),
    cap('cleaning_time', 'sensor', { name: 'Reinigungsdauer', attributes: { unit: 'min' } }, { value: 32 }),
    cap('cleaned_area', 'sensor', { name: 'Gereinigte Fläche', attributes: { unit: 'm²' } }, { value: 41.5 }),
    cap('locate', 'button', { name: 'Orten', commands: ['press'] }),
    cap(
      'suction',
      'select',
      { name: 'Saugstufe', commands: ['select_option'], attributes: { options: ['quiet', 'standard', 'strong', 'turbo'], value_labels: { quiet: 'Leise', standard: 'Standard', strong: 'Stark', turbo: 'Turbo' } } },
      { option: 'standard' }
    )
  ];
  if (o.water !== false) {
    out.push(
      cap(
        'water_volume',
        'select',
        { name: 'Wassermenge', commands: ['select_option'], attributes: { options: ['low', 'medium', 'high'], value_labels: { low: 'Niedrig', medium: 'Mittel', high: 'Hoch' } } },
        { option: 'medium' }
      )
    );
  }
  if (o.more !== false) {
    out.push(
      cap('main_brush_life', 'sensor', { name: 'Hauptbürste', attributes: { unit: '%' } }, { value: 63 }),
      cap('reset_main_brush', 'button', { name: 'Hauptbürste zurücksetzen', commands: ['press'] }),
      cap('carpet_boost', 'switch', { name: 'Teppichverstärkung', commands: ['turn_on', 'turn_off', 'toggle'] }, { on: true })
    );
  }
  return out;
}

export const deviceOf = (caps: Capability[], over: Partial<Device> = {}): Device => ({
  id: 'd1',
  name: 'Saugroboter',
  area: { id: 'a1', name: 'Flur' } as Device['area'],
  manufacturer: '',
  model: '',
  category: '',
  is_group: false,
  capabilities: caps,
  ...over
});
