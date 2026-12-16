// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import CapabilityControl from './CapabilityControl.svelte';

function climate(over: Partial<Capability> & { reported?: unknown } = {}): Capability {
  const { reported = { mode: 'heat', target_temperature: 21.5, current_temperature: 19.4 }, ...rest } = over;
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Heizung',
    type: 'climate',
    display_type: 'climate',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: { modes: ['off', 'heat', 'auto'], temperature_step: 0.5, min_temperature: 5, max_temperature: 30 },
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['set_target_temperature', 'set_mode'],
    ...rest
  };
}

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));
const ok = () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(async () => ok());
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// The dial is 260 x 240 on screen (scale 1): centre (130,130), radius 100.
function slider() {
  const el = screen.getByRole('slider', { name: 'Solltemperatur' });
  el.getBoundingClientRect = () => ({ left: 0, top: 0, width: 260, height: 240, right: 260, bottom: 240, x: 0, y: 0, toJSON() {} }) as DOMRect;
  (el as HTMLElement).setPointerCapture = vi.fn();
  (el as HTMLElement).releasePointerCapture = vi.fn();
  return el;
}
const ptr = (x: number, y: number) => ({ clientX: x, clientY: y, pointerId: 1, button: 0 });
// Point on the arc at the given share of the range (0 = min, 1 = max).
const at = (f: number): [number, number] => {
  const a = ((135 + 270 * f) * Math.PI) / 180;
  return [130 + 100 * Math.cos(a), 130 + 100 * Math.sin(a)];
};

test('Regler: Rolle, Name, Grenzen und Wert', () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  expect(s.getAttribute('aria-valuemin')).toBe('5');
  expect(s.getAttribute('aria-valuemax')).toBe('30');
  expect(s.getAttribute('aria-valuenow')).toBe('21.5');
  expect(s.getAttribute('aria-valuetext')).toBe('21,5 °C');
});

test('Tastatur: mehrere Tastendrücke senden genau einen Befehl nach der Pause', async () => {
  vi.useFakeTimers();
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.keyDown(s, { key: 'ArrowRight' });
  await fireEvent.keyDown(s, { key: 'ArrowRight' });
  await fireEvent.keyDown(s, { key: 'ArrowUp' });
  expect(s.getAttribute('aria-valuenow')).toBe('23');
  expect(fetchMock).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(700);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(sent()[0]).toEqual({ name: 'set_target_temperature', args: { value: 23 }, confirm: false });
});

test('Tastatur: Bild auf/ab = 1 °C, Pos1/Ende = Grenzen, Verlassen sendet sofort', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.keyDown(s, { key: 'PageUp' });
  expect(s.getAttribute('aria-valuenow')).toBe('22.5');
  await fireEvent.keyDown(s, { key: 'PageDown' });
  await fireEvent.keyDown(s, { key: 'PageDown' });
  expect(s.getAttribute('aria-valuenow')).toBe('20.5');
  await fireEvent.keyDown(s, { key: 'Home' });
  expect(s.getAttribute('aria-valuenow')).toBe('5');
  await fireEvent.keyDown(s, { key: 'End' });
  expect(s.getAttribute('aria-valuenow')).toBe('30');
  await fireEvent.keyDown(s, { key: 'ArrowRight' });
  expect(s.getAttribute('aria-valuenow')).toBe('30');
  await fireEvent.blur(s);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].args).toEqual({ value: 30 });
});

test('Ziehen: die Mitte folgt, gesendet wird erst beim Loslassen (ein Befehl)', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0.1)));
  await fireEvent.pointerMove(s, ptr(...at(0.5)));
  expect(s.getAttribute('aria-valuenow')).toBe('17.5');
  expect(screen.getByText('17,5')).toBeTruthy();
  await fireEvent.pointerMove(s, ptr(...at(0.8)));
  expect(fetchMock).not.toHaveBeenCalled();
  expect(s.getAttribute('aria-valuenow')).toBe('25');
  await fireEvent.pointerUp(s, ptr(...at(0.8)));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_target_temperature', args: { value: 25 }, confirm: false });
});

test('Tippen auf den Bogen setzt den Wert', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0)));
  await fireEvent.pointerUp(s, ptr(...at(0)));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].args).toEqual({ value: 5 });
});

test('Tippen in die Mitte (Text) tut nichts', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(130, 130));
  await fireEvent.pointerUp(s, ptr(130, 130));
  expect(fetchMock).not.toHaveBeenCalled();
});

test('Abbrechen (Pointer-Cancel) sendet nichts und springt zurück', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0.9)));
  expect(s.getAttribute('aria-valuenow')).not.toBe('21.5');
  await fireEvent.pointerCancel(s, ptr(...at(0.9)));
  expect(s.getAttribute('aria-valuenow')).toBe('21.5');
  expect(fetchMock).not.toHaveBeenCalled();
});

test('Esc während des Ziehens bricht ab (Ereignis verbraucht) und sendet nichts', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0.9)));
  // preventDefault: the event was taken (the dialog's Escape handling skips it, see stopPropagation in ArcSlider)
  expect(await fireEvent.keyDown(s, { key: 'Escape' })).toBe(false);
  expect(s.getAttribute('aria-valuenow')).toBe('21.5');
  await fireEvent.pointerUp(s, ptr(...at(0.9)));
  expect(fetchMock).not.toHaveBeenCalled();
});

test('Fehler: der Regler springt auf den gemeldeten Wert zurück', async () => {
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ error: { code: 'device_error', message: 'nein' } }), { status: 502, headers: { 'Content-Type': 'application/json' } }));
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0.9)));
  await fireEvent.pointerUp(s, ptr(...at(0.9)));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(s.getAttribute('aria-valuenow')).toBe('21.5'));
});

test('Erfolg: der gesendete Wert bleibt stehen, bis der Bericht kommt', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const s = slider();
  await fireEvent.pointerDown(s, ptr(...at(0.9)));
  await fireEvent.pointerUp(s, ptr(...at(0.9)));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(s.getAttribute('aria-valuenow')).toBe('27.5');
});

test('Deaktiviert (nur lesen): kein Befehl, Wert sichtbar, Schnellwahl gesperrt', async () => {
  render(CapabilityControl, { cap: climate({ level: 'view' }), detail: true });
  const s = slider();
  expect(s.getAttribute('aria-disabled')).toBe('true');
  expect(screen.getByText('21,5')).toBeTruthy();
  await fireEvent.pointerDown(s, ptr(...at(0.9)));
  await fireEvent.pointerUp(s, ptr(...at(0.9)));
  await fireEvent.keyDown(s, { key: 'ArrowRight' });
  await fireEvent.blur(s);
  expect(fetchMock).not.toHaveBeenCalled();
  expect(s.getAttribute('aria-valuenow')).toBe('21.5');
  expect((screen.getByRole('button', { name: 'Solltemperatur 20,0 °C' }) as HTMLButtonElement).disabled).toBe(true);
});

test('Ohne gemeldeten Sollwert: Mitte zeigt „–“, nichts zu bedienen', () => {
  render(CapabilityControl, { cap: climate({ reported: { mode: 'heat' } }), detail: true });
  const s = slider();
  expect(s.getAttribute('aria-disabled')).toBe('true');
  expect(s.getAttribute('aria-valuetext')).toBeNull();
  expect(screen.getByText('–')).toBeTruthy();
});

test('Schrittweite 1: ganze Zahl ohne Nachkommastelle', () => {
  render(CapabilityControl, { cap: climate({ attributes: { modes: [], temperature_step: 1, min_temperature: 10, max_temperature: 28 }, reported: { target_temperature: 21 } }), detail: true });
  expect(screen.getByText('21')).toBeTruthy();
  expect(slider().getAttribute('aria-valuetext')).toBe('21 °C');
});

test('Ohne Solltemperatur-Befehl: kein Regler, nur der Wert wie bisher', () => {
  render(CapabilityControl, { cap: climate({ commands: ['set_mode'] }), detail: true });
  expect(screen.queryByRole('slider')).toBeNull();
  expect(screen.getByText('Im Raum: 19,4 °C')).toBeTruthy();
});

test('Ohne detail: kein Regler, Darstellung unverändert', () => {
  render(CapabilityControl, { cap: climate() });
  expect(screen.queryByRole('slider')).toBeNull();
  expect(screen.getByText('Soll: 21,5 °C')).toBeTruthy();
});

test('− und + bleiben für einzelne Schritte', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  await fireEvent.click(screen.getByRole('button', { name: 'Wärmer' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].args).toEqual({ value: 22 });
});

// ---- Schnellwahl ----

test('Schnellwahl: 17/20/22, Tipp setzt sofort mit einem Befehl, aktueller Wert ist markiert', async () => {
  render(CapabilityControl, { cap: climate({ reported: { target_temperature: 20 } }), detail: true });
  expect(screen.getByRole('button', { name: 'Solltemperatur 17,0 °C' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Solltemperatur 20,0 °C' }).getAttribute('aria-pressed')).toBe('true');
  expect(screen.getByRole('button', { name: 'Solltemperatur 22,0 °C' }).getAttribute('aria-pressed')).toBe('false');
  await fireEvent.click(screen.getByRole('button', { name: 'Solltemperatur 22,0 °C' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_target_temperature', args: { value: 22 }, confirm: false });
  expect(slider().getAttribute('aria-valuenow')).toBe('22');
});

test('Schnellwahl: nur Werte im Bereich und auf dem Raster des Geräts', () => {
  render(CapabilityControl, { cap: climate({ attributes: { modes: [], temperature_step: 1, min_temperature: 18, max_temperature: 30 } }), detail: true });
  expect(screen.queryByRole('button', { name: /Solltemperatur 17/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'Solltemperatur 20 °C' })).toBeTruthy();
  cleanup();
  render(CapabilityControl, { cap: climate({ attributes: { modes: [], temperature_step: 5, min_temperature: 5, max_temperature: 30 } }), detail: true });
  // 17 und 22 liegen nicht auf dem 5er-Raster, 20 schon
  expect(screen.queryByRole('button', { name: /Solltemperatur 17/ })).toBeNull();
  expect(screen.queryByRole('button', { name: /Solltemperatur 22/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'Solltemperatur 20 °C' })).toBeTruthy();
});

test('Schnellwahl: Fehler lässt den Regler zurückspringen', async () => {
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ error: { code: 'device_error', message: 'nein' } }), { status: 502, headers: { 'Content-Type': 'application/json' } }));
  render(CapabilityControl, { cap: climate(), detail: true });
  await fireEvent.click(screen.getByRole('button', { name: 'Solltemperatur 17,0 °C' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(slider().getAttribute('aria-valuenow')).toBe('21.5'));
});
