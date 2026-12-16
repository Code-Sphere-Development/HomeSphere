// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import type { Capability, CapabilityState } from '$lib/devices';
import { cap, deviceOf, userDesk } from '$lib/desk-fixtures';
import { locale, t } from '$lib/i18n';
import specs from './builtin-specs.json';
import Desk from './builtin/Desk.svelte';
import type { BoundCapability, WidgetHost, WidgetProps } from './contract';
import { boundCapabilities } from './host';
import { createRegistry, specFromJSON, type BuiltinSpecJSON } from './registry';

vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

function mount(caps: Capability[], over: Partial<WidgetProps> = {}, config: Record<string, unknown> = {}) {
  const device = deviceOf(caps);
  const states = new Map(caps.map((c) => [c.id, c.state]));
  const command = vi.fn(async () => {});
  const host = {
    t: (k: string, p?: Record<string, string | number>) => t(k, p),
    locale: 'de',
    state: (id: string): CapabilityState | undefined => states.get(id),
    command,
    openDetails: vi.fn()
  } as unknown as WidgetHost;
  const bound: BoundCapability[] = caps.map((c) => ({ cap: c, device }));
  const props = { config, bound, size: { w: 4, h: 3 }, formFactor: 'desktop', readOnly: false, host, ...over } as WidgetProps;
  const view = render(Desk, props);
  return { ...view, command, host, caps };
}
/** The text of a node with no-break spaces as plain ones (a tile glues number and unit) and trimmed. */
const norm = (el: HTMLElement) => (el.textContent ?? '').replace(/\u00a0/g, ' ').trim();
const byKey = (caps: Capability[], key: string) => caps.find((c) => c.key === key)!;

beforeEach(() => locale.set('de'));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const slider = () => screen.getByRole('slider', { name: 'Zielhöhe' });
/** A bar 200 px high, top at 0: y = 200 is the lowest height, y = 0 the highest. */
function barRect(el: HTMLElement) {
  el.getBoundingClientRect = () => ({ left: 0, top: 0, width: 44, height: 200, right: 44, bottom: 200, x: 0, y: 0, toJSON() {} }) as DOMRect;
  el.setPointerCapture = vi.fn();
  el.releasePointerCapture = vi.fn();
  return el;
}
const ptr = (y: number) => ({ clientX: 20, clientY: y, pointerId: 1, button: 0 });

// ---------------------------------------------------------------- spec and binding

test('Spezifikation: Schreibtisch-Widget für den Anzeigetyp desk, nicht mehr das Rollladen-Widget', () => {
  const r = createRegistry();
  for (const j of specs as BuiltinSpecJSON[]) if (['cover', 'desk'].includes(j.type)) r.registerBuiltin(specFromJSON(j, { de: j.type, en: j.type }, 'mdi:x'), Desk);
  expect(r.listWidgets({ displayType: 'desk' }).map((w) => w.spec.type)).toEqual(['desk']);
  expect(r.listWidgets({ displayType: 'shade' }).map((w) => w.spec.type)).toEqual(['cover']);
  const desk = (specs as BuiltinSpecJSON[]).find((s) => s.type === 'desk')!;
  expect(desk.binding).toBe('capability');
  expect(desk.sizes.default.desktop).toEqual({ w: 4, h: 3 });
  expect(desk.sizes.min).toEqual({ w: 2, h: 1 });
});

test('Bindung: ein Schreibtisch-Widget erreicht die Nebenwerte seines Geräts, jedes andere nur seine Fähigkeit', () => {
  const caps = userDesk();
  const device = deviceOf(caps);
  const ids = (type: string) => boundCapabilities({ type, capability_id: caps[0].id }, [device]).map((b) => b.cap.id);
  expect(ids('desk')[0]).toBe(caps[0].id);
  expect(ids('desk').sort()).toEqual(caps.map((c) => c.id).sort());
  expect(ids('cover')).toEqual([caps[0].id]);
  // What the viewer may not see stays out.
  const hidden = userDesk();
  hidden[2].level = 'none';
  expect(boundCapabilities({ type: 'desk', capability_id: hidden[0].id }, [deviceOf(hidden)]).some((b) => b.cap.id === hidden[2].id)).toBe(false);
});

// ---------------------------------------------------------------- large

test('groß: Höhe, erreichte Position, Zustand und Positions-Knöpfe', () => {
  mount(userDesk());
  expect(screen.getByTestId('desk-height').textContent).toContain('72');
  expect(screen.getByTestId('desk-height').textContent).toContain('cm');
  expect(screen.getByTestId('desk-sub').textContent).toBe('Sitzen · steht still');
  const sit = screen.getByRole('button', { name: 'Sitzen · 72' });
  const stand = screen.getByRole('button', { name: 'Stehen · 121,5' });
  expect(sit.getAttribute('aria-pressed')).toBe('true');
  expect(stand.getAttribute('aria-pressed')).toBe('false');
});

test('groß: Balken ist ein senkrechter Regler mit Wert in cm', () => {
  mount(userDesk());
  const s = slider();
  expect(s.getAttribute('aria-orientation')).toBe('vertical');
  expect(s.getAttribute('aria-valuemin')).toBe('72');
  expect(s.getAttribute('aria-valuemax')).toBe('122');
  expect(s.getAttribute('aria-valuenow')).toBe('72');
  expect(s.getAttribute('aria-valuetext')).toBe('72 cm');
});

test('Regler: Tastatur sendet nach der Pause genau einen Befehl an die Zielhöhe', async () => {
  vi.useFakeTimers();
  const { command, caps } = mount(userDesk());
  const s = slider();
  await fireEvent.keyDown(s, { key: 'ArrowUp' });
  await fireEvent.keyDown(s, { key: 'ArrowUp' });
  await fireEvent.keyDown(s, { key: 'PageUp' });
  expect(s.getAttribute('aria-valuetext')).toBe('78 cm');
  expect(command).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(700);
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 78 });
});

test('Regler: Pos1 und Ende springen auf Minimum und Maximum, Pfeil ist ein Schritt (0,5 cm)', async () => {
  vi.useFakeTimers();
  const { command, caps } = mount(userDesk());
  const s = slider();
  await fireEvent.keyDown(s, { key: 'End' });
  expect(s.getAttribute('aria-valuetext')).toBe('122 cm');
  await fireEvent.keyDown(s, { key: 'ArrowDown' });
  expect(s.getAttribute('aria-valuetext')).toBe('121,5 cm');
  await vi.advanceTimersByTimeAsync(700);
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 121.5 });
});

test('Regler: Ziehen sendet erst beim Loslassen, die Füllung bleibt bei der echten Höhe', async () => {
  const { command, caps } = mount(userDesk());
  const s = barRect(slider());
  await fireEvent.pointerDown(s, ptr(100)); // half way: 97 cm
  expect(s.getAttribute('aria-valuetext')).toBe('97 cm');
  await fireEvent.pointerMove(s, ptr(60)); // 107 cm
  expect(s.getAttribute('aria-valuetext')).toBe('107 cm');
  expect(command).not.toHaveBeenCalled();
  // The bubble shows the chosen height while the display still says 72 cm.
  expect(screen.getByTestId('desk-height').textContent).toContain('72');
  await fireEvent.pointerUp(s, ptr(60));
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 107 });
});

test('Regler: Antippen setzt die Höhe, Abbruch sendet nichts, Fehler springt zurück', async () => {
  const { command } = mount(userDesk());
  const s = barRect(slider());
  await fireEvent.pointerDown(s, ptr(0));
  await fireEvent.pointerCancel(s, ptr(0));
  expect(command).not.toHaveBeenCalled();
  expect(s.getAttribute('aria-valuetext')).toBe('72 cm');

  command.mockRejectedValueOnce(new Error('refused'));
  await fireEvent.pointerDown(s, ptr(0));
  await fireEvent.pointerUp(s, ptr(0));
  expect(command).toHaveBeenCalledTimes(1);
  await vi.waitFor(() => expect(s.getAttribute('aria-valuetext')).toBe('72 cm'));
});

test('Positions-Knopf sendet die gespeicherte Höhe an die Zielhöhe', async () => {
  const { command, caps } = mount(userDesk());
  await fireEvent.click(screen.getByRole('button', { name: 'Stehen · 121,5' }));
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 121.5 });
});

test('Hoch, Stopp und Runter senden die Befehle des cover', async () => {
  const { command, caps } = mount(userDesk());
  await fireEvent.click(screen.getByRole('button', { name: 'Hoch' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Stopp' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Runter' }));
  expect(command.mock.calls.map((c) => c.slice(0, 2))).toEqual([
    [caps[0].id, 'open'],
    [caps[0].id, 'stop'],
    [caps[0].id, 'close']
  ]);
});

test('Positionen: eigene Namen aus den Widget-Optionen, manuelle Auswahl der Fähigkeiten', () => {
  const caps = userDesk();
  mount(caps, {}, { position_1_name: 'Tief', position_2_name: 'Hoch hinaus', position_2_capability_id: byKey(caps, 'preset_2_position').id });
  expect(screen.getByRole('button', { name: 'Tief · 72' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Hoch hinaus · 121,5' })).toBeTruthy();
});

test('Zustand: fährt hoch', () => {
  const caps = userDesk();
  caps[0].state.reported = { operation: 'opening', position: 40 };
  caps[1].state.reported = { value: 90 };
  mount(caps);
  expect(screen.getByTestId('desk-sub').textContent).toBe('fährt hoch');
  expect(screen.getByTestId('desk-height').textContent).toContain('90');
});

test('nur lesen: keine Bedienelemente, der Balken zeigt nur an', () => {
  mount(userDesk(), { readOnly: true });
  expect(screen.queryByRole('button', { name: 'Hoch' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Stehen · 121,5' })).toBeNull();
  expect(slider().getAttribute('aria-readonly')).toBe('true');
  expect(slider().getAttribute('tabindex')).toBe('-1');
  expect(screen.getByTestId('desk-height').textContent).toContain('72');
});

test('nicht erreichbar: Hinweis, keine Bedienung', () => {
  const caps = userDesk();
  caps[0].state.availability = 'unavailable';
  mount(caps);
  expect(screen.getByText(/Nicht verfügbar/)).toBeTruthy();
  expect((screen.getByRole('button', { name: 'Hoch' }) as HTMLButtonElement).disabled).toBe(true);
});

test('fehlende Werte: Strich', () => {
  const caps = userDesk();
  caps[1].state.reported = {};
  mount(caps);
  expect(screen.getByTestId('desk-height').textContent).toBe('–');
});

test('Tisch ohne Nebenwerte: Regler in Prozent über set_position, keine Positions-Knöpfe', async () => {
  vi.useFakeTimers();
  const cover = cap('cover', 'desk', 'cover', 'Tisch', { operation: 'idle', position: 40 }, ['open', 'close', 'stop', 'set_position']);
  const { command } = mount([cover]);
  expect(screen.getByTestId('desk-height').textContent).toContain('40');
  expect(screen.queryByRole('button', { name: /·/ })).toBeNull();
  const s = screen.getByRole('slider', { name: 'Position' });
  expect(s.getAttribute('aria-valuetext')).toBe('40 %');
  await fireEvent.keyDown(s, { key: 'ArrowUp' });
  await vi.advanceTimersByTimeAsync(700);
  expect(command).toHaveBeenCalledWith(cover.id, 'set_position', { value: 41 });
});

test('Tisch ohne jeden Wertebefehl: der Balken ist nur Anzeige', () => {
  const cover = cap('cover', 'desk', 'cover', 'Tisch', { position: 40 }, ['open', 'close']);
  mount([cover]);
  expect(screen.getByRole('slider', { name: 'Position' }).getAttribute('aria-readonly')).toBe('true');
});

// ---------------------------------------------------------------- small

test('klein: Name, "72 cm · Sitzen" und ein Knopf zur anderen Position', async () => {
  const { command, caps } = mount(userDesk(), { size: { w: 3, h: 1 } });
  expect(norm(screen.getByTestId('tile-state'))).toBe('72 cm · Sitzen');
  expect(screen.queryByRole('slider')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Zu „Stehen“ fahren' }));
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 121.5 });
});

test('klein: auf der oberen Position führt der Knopf nach unten; Tipp auf die Kachel öffnet die Details', async () => {
  const caps = userDesk();
  caps[1].state.reported = { value: 121.5 };
  const { command, host } = mount(caps, { size: { w: 3, h: 1 } });
  expect(norm(screen.getByTestId('tile-state'))).toBe('121,5 cm · Stehen');
  await fireEvent.click(screen.getByRole('button', { name: 'Zu „Sitzen“ fahren' }));
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 72 });
  await fireEvent.click(screen.getByText('Schreibtisch'));
  expect(host.openDetails).toHaveBeenCalledWith(caps[0].id);
});

test('klein, zwei Zellen breit: Name oben, "72 cm · Sitzen" und der Knopf in einer Zeile darunter', async () => {
  const { command, caps } = mount(userDesk(), { size: { w: 2, h: 1 } });
  expect(screen.queryByTestId('tile-state')).toBeNull();
  expect(norm(document.querySelector('.readout') as HTMLElement)).toBe('72 cm · Sitzen');
  await fireEvent.click(screen.getByRole('button', { name: 'Zu „Stehen“ fahren' }));
  expect(command).toHaveBeenCalledWith(byKey(caps, 'tisch_zielposition').id, 'set_value', { value: 121.5 });
});

test('klein: ohne zwei Positionen kein Knopf, nur lesen ebenfalls nicht', () => {
  const caps = userDesk().filter((c) => c.key !== 'preset_2_position');
  mount(caps, { size: { w: 3, h: 1 } });
  expect(screen.queryByRole('button', { name: /fahren/ })).toBeNull();
  cleanup();
  mount(userDesk(), { size: { w: 3, h: 1 }, readOnly: true });
  expect(screen.queryByRole('button', { name: /fahren/ })).toBeNull();
});

test('klein im Pill-Stil bleibt eine Kachel mit Knopf', () => {
  mount(userDesk(), { size: { w: 3, h: 1 } }, { style: 'pill' });
  expect(screen.getByRole('button', { name: 'Zu „Stehen“ fahren' })).toBeTruthy();
});
