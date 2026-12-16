import { expect, test } from 'vitest';
import type { Capability, CapabilityState } from '$lib/devices';
import { detectVacuum, errorText, selectOptions, sensorNumber, vacuumPhase, vacuumPrimary, vacuumRooms } from './vacuum';

const st = (reported: unknown, availability = 'available'): CapabilityState =>
  ({ availability, reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false }) as CapabilityState;

function cap(key: string, type: string, over: Partial<Capability> = {}): Capability {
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
    state: st({}),
    commands: [],
    ...over
  } as Capability;
}

test('Phasen: Zustandskennungen von Dreame und Standard', () => {
  expect(vacuumPhase('cleaning')).toBe('cleaning');
  expect(vacuumPhase('sweeping')).toBe('cleaning');
  expect(vacuumPhase('sweeping_and_mopping')).toBe('cleaning');
  expect(vacuumPhase('paused')).toBe('paused');
  expect(vacuumPhase('returning')).toBe('returning');
  expect(vacuumPhase('returning_to_wash')).toBe('returning');
  expect(vacuumPhase('charging')).toBe('docked');
  expect(vacuumPhase('docked')).toBe('docked');
  expect(vacuumPhase('error')).toBe('error');
  expect(vacuumPhase('idle')).toBe('idle');
  expect(vacuumPhase('upgrading')).toBe('idle');
  expect(vacuumPhase(undefined)).toBe('unknown');
});

test('Haupttaste: Pause beim Reinigen, Fortsetzen bei Pause, sonst Start – nur was das Gerät anbietet', () => {
  const all = ['start', 'pause', 'stop', 'return_home'];
  expect(vacuumPrimary(all, 'cleaning')).toEqual({ command: 'pause', label: 'pause' });
  expect(vacuumPrimary(all, 'paused')).toEqual({ command: 'start', label: 'resume' });
  expect(vacuumPrimary(all, 'docked')).toEqual({ command: 'start', label: 'start' });
  expect(vacuumPrimary(all, 'returning')).toEqual({ command: 'start', label: 'start' });
  expect(vacuumPrimary(all, undefined)).toEqual({ command: 'start', label: 'start' });
  expect(vacuumPrimary(['start', 'stop'], 'cleaning')).toBeNull();
  expect(vacuumPrimary(['pause'], 'docked')).toBeNull();
  expect(vacuumPrimary([], 'docked')).toBeNull();
});

test('Räume: nur Einträge mit Name und brauchbarer Kennung, ohne Doppelte', () => {
  const rooms = vacuumRooms({
    attributes: { rooms: [{ id: '1', name: 'Küche' }, { id: 2, name: ' Bad ' }, { id: '1', name: 'doppelt' }, { id: 'a,b', name: 'Komma' }, { id: '4', name: '' }, { name: 'ohne' }, null, 'x'] }
  });
  expect(rooms).toEqual([
    { id: '1', name: 'Küche' },
    { id: '2', name: 'Bad' }
  ]);
  expect(vacuumRooms({ attributes: {} })).toEqual([]);
  expect(vacuumRooms({ attributes: { rooms: 'x' } })).toEqual([]);
});

test('Erkennung: Akku, Laden, Fehler, Zeit/Fläche, Suchen, Modi in fester Reihenfolge, Verbrauchsteile, Rest', () => {
  const vac = cap('vacuum', 'vacuum');
  const caps = [
    vac,
    cap('state', 'sensor'),
    cap('battery', 'sensor', { display_type: 'battery' }),
    cap('charging', 'binary_sensor'),
    cap('error', 'sensor'),
    cap('cleaning_time', 'sensor'),
    cap('cleaned_area', 'sensor'),
    cap('locate', 'button'),
    cap('water_volume', 'select'),
    cap('suction', 'select'),
    cap('main_brush_life', 'sensor', { name: 'Hauptbürste' }),
    cap('filter_life', 'sensor', { name: 'Filter' }),
    cap('dnd', 'switch'),
    cap('hidden', 'sensor', { level: 'none' })
  ];
  const s = detectVacuum(caps, vac);
  expect(s.battery?.key).toBe('battery');
  expect(s.charging?.key).toBe('charging');
  expect(s.error?.key).toBe('error');
  expect(s.time?.key).toBe('cleaning_time');
  expect(s.area?.key).toBe('cleaned_area');
  expect(s.locate?.key).toBe('locate');
  expect(s.modes.map((c) => c.key)).toEqual(['suction', 'water_volume']);
  expect(s.wear.map((c) => c.name)).toEqual(['Filter', 'Hauptbürste']);
  // Everything else stays reachable ("Weitere"); the plain state sensor repeats the vacuum and the hidden one is not the viewer's.
  expect(s.rest.map((c) => c.key)).toEqual(['dnd']);
});

test('Erkennung: ein Staubsauger allein bleibt ein Staubsauger ohne alles andere', () => {
  const vac = cap('vacuum', 'vacuum');
  const s = detectVacuum([vac], vac);
  expect([s.battery, s.charging, s.error, s.time, s.area, s.locate]).toEqual([undefined, undefined, undefined, undefined, undefined, undefined]);
  expect(s.modes).toEqual([]);
  expect(s.rest).toEqual([]);
});

test('Auswahloptionen, Messwert, Fehlertext', () => {
  expect(selectOptions({ attributes: { options: ['a', '', 3, 'b'] } })).toEqual(['a', 'b']);
  expect(selectOptions({ attributes: {} })).toEqual([]);
  expect(sensorNumber(st({ value: 80 }))).toBe(80);
  expect(sensorNumber(st({ value: 80 }, 'unavailable'))).toBeUndefined();
  expect(sensorNumber(undefined)).toBeUndefined();

  const err = cap('error', 'sensor', { attributes: { value_labels: { brush: 'Bürste verheddert' } } });
  expect(errorText(err, st({ value: 'no_error' }))).toBe('');
  expect(errorText(err, st({ value: 'none' }))).toBe('');
  expect(errorText(err, st({ value: 'brush' }))).toBe('Bürste verheddert');
  expect(errorText(err, st({ value: 'wheel' }))).toBe('wheel');
  expect(errorText(err, st({ value: 'brush' }, 'unavailable'))).toBe('');
  expect(errorText(undefined, st({ value: 'brush' }))).toBe('');
});
