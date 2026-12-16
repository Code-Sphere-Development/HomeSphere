import { beforeEach, expect, test } from 'vitest';
import { convertLength, deskMotion, deskPick, deskView, detectDesk, lengthUnit, positionNames, reachedPosition } from './desk';
import { cap, userDesk } from './desk-fixtures';
import { locale, t } from './i18n';

beforeEach(() => locale.set('de'));

const names = (cs: { name: string }[]) => cs.map((c) => c.name);

test('detectDesk: der Schreibtisch des Nutzers', () => {
  const caps = userDesk();
  const s = detectDesk(caps, caps[0]);
  expect(s.height?.name).toBe('Tisch Position');
  expect(s.target?.name).toBe('Tisch Zielposition');
  // The target is not a stored position; the buttons, the motor current and the impulse counters are no heights.
  expect(names(s.positions)).toEqual(['Preset 1 Position', 'Preset 2 Position']);
});

test('detectDesk: ein Tisch nur mit cover hat keine Nebenwerte', () => {
  const cover = cap('cover', 'desk', 'cover', 'Tisch', { position: 50 }, ['open', 'close', 'stop']);
  expect(detectDesk([cover], cover)).toEqual({ cover, height: undefined, target: undefined, positions: [] });
});

test('detectDesk: englische Namen und mm', () => {
  const cover = cap('cover', 'desk', 'cover', 'Desk', { position: 50 }, ['open', 'close']);
  const caps = [
    cover,
    cap('sensor', 'generic', 'desk_height', 'Desk Height', { value: 720 }, [], { unit: 'mm' }),
    cap('number', 'generic', 'target_height', 'Target Height', { value: 720 }, ['set_value'], { unit: 'mm', min: 720, max: 1220, step: 5 }),
    cap('number', 'generic', 'memory_2', 'Memory 2', { value: 1215 }, ['set_value'], { unit: 'mm' }),
    cap('number', 'generic', 'memory_1', 'Memory 1', { value: 720 }, ['set_value'], { unit: 'mm' }),
    cap('number', 'generic', 'volume', 'Volume', { value: 3 }, ['set_value'], { unit: '%' })
  ];
  const s = detectDesk(caps, cover);
  expect(s.height?.key).toBe('desk_height');
  expect(s.target?.key).toBe('target_height');
  // Sorted by name; the number without a length unit is no position.
  expect(s.positions.map((c) => c.key)).toEqual(['memory_1', 'memory_2']);
});

test('detectDesk: höchstens vier Positionen, nach Name sortiert', () => {
  const caps = userDesk();
  for (let i = 3; i <= 7; i++) caps.push(cap('number', 'generic', `preset_${i}_position`, `Preset ${i} Position`, { value: 80 + i }, ['set_value'], { unit: 'cm' }));
  expect(names(detectDesk(caps, caps[0]).positions)).toEqual(['Preset 1 Position', 'Preset 2 Position', 'Preset 3 Position', 'Preset 4 Position']);
});

test('detectDesk: Auswahl im Widget – Kennung gewinnt, none lässt weg, unbekannt ist automatisch', () => {
  const caps = userDesk();
  const [cover, , , p1, p2] = caps;
  const s = detectDesk(caps, cover, { height: 'none', target: 'none', positions: ['', p1.id] });
  expect(s.height).toBeUndefined();
  expect(s.target).toBeUndefined();
  // Slot 1 is automatic (Preset 1), slot 2 names Preset 1 again: no duplicate.
  expect(s.positions.map((c) => c.id)).toEqual([p1.id]);
  const swapped = detectDesk(caps, cover, { positions: [p2.id, p1.id] });
  expect(swapped.positions.map((c) => c.id)).toEqual([p2.id, p1.id]);
  expect(detectDesk(caps, cover, { height: 'gibt-es-nicht' }).height?.name).toBe('Tisch Position');
  expect(detectDesk(caps, cover, { positions: ['none', ''] }).positions.map((c) => c.name)).toEqual(['Preset 2 Position']);
});

test('deskPick liest die Widget-Optionen', () => {
  expect(deskPick({ height_capability_id: ' a ', target_capability_id: 'none', position_2_capability_id: 'x' })).toEqual({
    height: 'a',
    target: 'none',
    positions: ['', 'x', '', '']
  });
});

test('Längen: Einheit und Umrechnung', () => {
  const c = cap('sensor', 'generic', 'h', 'H', { value: 1 }, [], { unit: ' CM ' });
  expect(lengthUnit(c)).toBe('cm');
  expect(lengthUnit(cap('sensor', 'generic', 'a', 'A', { value: 1 }, [], { unit: 'A' }))).toBeUndefined();
  expect(lengthUnit(cap('sensor', 'generic', 'a', 'A', { value: 1, unit: 'm' }))).toBe('m');
  expect(convertLength(720, 'mm', 'cm')).toBeCloseTo(72);
  expect(convertLength(1.2, 'm', 'cm')).toBeCloseTo(120);
  expect(convertLength(5, undefined, 'cm')).toBe(5);
});

test('Bewegung: operation des Kerns', () => {
  expect(deskMotion({ operation: 'idle', position: 100 })).toBe('idle');
  expect(deskMotion({ operation: 'opening' })).toBe('up');
  expect(deskMotion({ current_operation: 'closing' })).toBe('down');
  expect(deskMotion({ state: 'opening' })).toBe('up');
  expect(deskMotion({ position: 3 })).toBeUndefined();
});

test('Namen der Positionen: Sitzen/Stehen bei zweien, sonst der bereinigte Name, eigener Name gewinnt', () => {
  const caps = userDesk();
  const two = [caps[3], caps[4]];
  expect(positionNames(two, [72, 121.5], 'Schreibtisch', {}, t)).toEqual(['Sitzen', 'Stehen']);
  // The stored heights decide which is low and which high.
  expect(positionNames(two, [121.5, 72], 'Schreibtisch', {}, t)).toEqual(['Stehen', 'Sitzen']);
  expect(positionNames(two, [72, 121.5], 'Schreibtisch', { position_2_name: ' Hoch ' }, t)).toEqual(['Sitzen', 'Hoch']);
  const three = [...two, cap('number', 'generic', 'k', 'Schreibtisch Küche Position', { value: 100 }, ['set_value'], { unit: 'cm' })];
  expect(positionNames(three, [72, 121.5, 100], 'Schreibtisch', {}, t)).toEqual(['Preset 1', 'Preset 2', 'Küche']);
  locale.set('en');
  expect(positionNames(two, [72, 121.5], 'Desk', {}, t)).toEqual(['Sitting', 'Standing']);
});

test('reachedPosition: Toleranz eine Schrittweite, die nächste gewinnt', () => {
  expect(reachedPosition(72, [72, 121.5], 0.5)).toBe(0);
  expect(reachedPosition(121, [72, 121.5], 0.5)).toBe(1);
  expect(reachedPosition(120.9, [72, 121.5], 0.5)).toBe(-1);
  expect(reachedPosition(undefined, [72], 0.5)).toBe(-1);
  expect(reachedPosition(80, [undefined, 80.2], 0.5)).toBe(1);
});

test('deskView: Höhe, Position und Zustand des Nutzer-Tisches', () => {
  const caps = userDesk();
  const view = deskView(detectDesk(caps, caps[0]), (id) => caps.find((c) => c.id === id)?.state, {}, t, 'Schreibtisch');
  expect(view.scale).toMatchObject({ mode: 'length', min: 72, max: 122, step: 0.5, unit: 'cm' });
  expect(view.heightText).toBe('72 cm');
  expect(view.fill).toBe(72);
  expect(view.reached).toBe(0);
  expect(view.positions.map((p) => p.text)).toEqual(['Sitzen · 72', 'Stehen · 121,5']);
  expect(view.motion).toBe('steht still');
  expect(view.moving).toBe(false);
});

test('deskView: ohne Höhen-Sensor und Ziel zählt die Position des cover in Prozent', () => {
  const cover = cap('cover', 'desk', 'cover', 'Tisch', { position: 40 }, ['set_position']);
  const view = deskView(detectDesk([cover], cover), () => cover.state, {}, t, 'Tisch');
  expect(view.scale).toMatchObject({ mode: 'percent', min: 0, max: 100 });
  expect(view.heightText).toBe('40 %');
  expect(view.positions).toEqual([]);
  const none = cap('cover', 'desk', 'cover', 'Tisch', {}, []);
  expect(deskView(detectDesk([none], none), () => none.state, {}, t, 'Tisch').heightText).toBe('–');
});
