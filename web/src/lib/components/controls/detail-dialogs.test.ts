// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import CapabilityControl from './CapabilityControl.svelte';

const hist = vi.hoisted(() => ({ cachedHistory: vi.fn() }));
vi.mock('$lib/widgets/history-cache', () => ({ cachedHistory: hist.cachedHistory, clearHistoryCache: () => {} }));

function cap(over: Partial<Capability> & { reported?: unknown } = {}): Capability {
  const { reported = {}, ...rest } = over;
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Haupt',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...rest
  };
}

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));

beforeEach(() => {
  locale.set('de');
  hist.cachedHistory.mockReset();
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// ---- Thermostat ----

const climate = (over: Partial<Capability> & { reported?: unknown } = {}) =>
  cap({
    type: 'climate',
    display_type: 'climate',
    commands: ['set_target_temperature', 'set_mode'],
    attributes: { modes: ['off', 'heat', 'auto'], temperature_step: 0.5, min_temperature: 5, max_temperature: 30 },
    reported: { mode: 'heat', target_temperature: 21.5, current_temperature: 21.8 },
    ...over
  });

test('Thermostat: Solltemperatur groß, runde Tasten, Raumtemperatur darunter', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  expect(screen.getByText('21,5')).toBeTruthy();
  expect(screen.getByText('Im Raum: 21,8 °C')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Wärmer' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_target_temperature', args: { value: 22 }, confirm: false });
  await fireEvent.click(screen.getByRole('button', { name: 'Kälter' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent()[1].args).toEqual({ value: 21 });
});

test('Thermostat: bis vier Betriebsarten als Tastenreihe (radiogroup), Tipp setzt die Art', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  const group = screen.getByRole('radiogroup', { name: 'Betriebsart' });
  expect(group).toBeTruthy();
  expect(screen.queryByRole('combobox')).toBeNull();
  const radios = screen.getAllByRole('radio');
  expect(radios.map((r) => r.textContent?.trim())).toEqual(['Aus', 'Heizen', 'Automatisch']);
  expect(screen.getByRole('radio', { name: 'Heizen' }).getAttribute('aria-checked')).toBe('true');
  await fireEvent.click(screen.getByRole('radio', { name: 'Aus' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_mode', args: { mode: 'off' }, confirm: false });
});

test('Thermostat: Pfeiltaste wählt die nächste Betriebsart', async () => {
  render(CapabilityControl, { cap: climate(), detail: true });
  await fireEvent.keyDown(screen.getByRole('radio', { name: 'Heizen' }), { key: 'ArrowRight' });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].args).toEqual({ mode: 'auto' });
});

test('Thermostat: mehr als vier Betriebsarten bleiben eine Auswahlliste', () => {
  render(CapabilityControl, { cap: climate({ attributes: { modes: ['off', 'heat', 'cool', 'auto', 'dry'] } }), detail: true });
  expect(screen.queryByRole('radiogroup')).toBeNull();
  expect(screen.getByRole('combobox', { name: 'Betriebsart' })).toBeTruthy();
});

test('Thermostat ohne detail: unverändert mit Auswahlliste', () => {
  render(CapabilityControl, { cap: climate() });
  expect(screen.getByRole('combobox', { name: 'Betriebsart' })).toBeTruthy();
  expect(screen.getByText('Soll: 21,5 °C')).toBeTruthy();
});

// ---- Licht ----

const light = (over: Partial<Capability> & { reported?: unknown } = {}) =>
  cap({
    type: 'light',
    display_type: 'light',
    commands: ['turn_on', 'turn_off', 'set_brightness', 'set_color_temp', 'set_color'],
    attributes: { min_kelvin: 2000, max_kelvin: 6500 },
    reported: { on: true, brightness: 70, color_temp: 2700, color: '#ffffff' },
    ...over
  });

test('Licht: runde An/Aus-Taste schaltet aus', async () => {
  render(CapabilityControl, { cap: light(), detail: true });
  const power = screen.getByRole('switch', { name: 'Haupt' });
  expect(power.getAttribute('aria-checked')).toBe('true');
  await fireEvent.click(power);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].name).toBe('turn_off');
});

test('Licht: echte Regler mit Namen, Farbtemperatur ohne rohe Zahl als Hauptangabe', () => {
  render(CapabilityControl, { cap: light(), detail: true });
  const b = screen.getByRole('slider', { name: 'Helligkeit' }) as HTMLInputElement;
  expect(b.value).toBe('70');
  const c = screen.getByRole('slider', { name: 'Lichtfarbe' }) as HTMLInputElement;
  expect(c.value).toBe('2700');
  expect(c.getAttribute('aria-valuetext')).toBe('Warm, 2700 K');
  expect(screen.getByText('Warm', { selector: 'strong' })).toBeTruthy();
});

test('Licht: Farbtemperatur läuft von warm (Minimum, links) nach kalt (Maximum, rechts)', async () => {
  const { container } = render(CapabilityControl, { cap: light({ reported: { on: true, brightness: 10, color_temp: 2000 } }), detail: true });
  const ct = container.querySelector('.big.ct') as HTMLElement;
  expect(ct.getAttribute('style')).toContain('--pos: 0%');
  cleanup();
  const warm = render(CapabilityControl, { cap: light({ reported: { on: true, brightness: 10, color_temp: 6500 } }), detail: true });
  expect((warm.container.querySelector('.big.ct') as HTMLElement).getAttribute('style')).toContain('--pos: 100%');
});

test('Licht: Schnellwahl Helligkeit 25/50/100 und Lichtfarbe', async () => {
  render(CapabilityControl, { cap: light(), detail: true });
  await fireEvent.click(screen.getByRole('button', { name: 'Helligkeit 25 %' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_brightness', args: { value: 25 }, confirm: false });
  await fireEvent.click(screen.getByRole('button', { name: 'Tageslicht' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent()[1]).toEqual({ name: 'set_color_temp', args: { kelvin: 6500 }, confirm: false });
});

test('Licht: Lichtfarben-Werte bleiben im Bereich des Geräts', async () => {
  render(CapabilityControl, { cap: light({ attributes: { min_kelvin: 3000, max_kelvin: 5000 }, reported: { on: true, color_temp: 4000 } }), detail: true });
  await fireEvent.click(screen.getByRole('button', { name: 'Warm' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].args).toEqual({ kelvin: 3000 });
  await fireEvent.click(screen.getByRole('button', { name: 'Tageslicht' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent()[1].args).toEqual({ kelvin: 5000 });
  expect(screen.getByRole('button', { name: 'Neutral' }).getAttribute('aria-pressed')).toBe('true');
});

test('Licht ohne Farbtemperatur: keine Lichtfarbe, keine Chips dafür', () => {
  render(CapabilityControl, { cap: light({ commands: ['turn_on', 'turn_off', 'set_brightness'] }), detail: true });
  expect(screen.queryByRole('button', { name: 'Warm' })).toBeNull();
  expect(screen.queryByRole('slider', { name: 'Lichtfarbe' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Helligkeit 50 %' })).toBeTruthy();
});

test('Licht: Farbfeld bleibt mit der bisherigen Funktion', async () => {
  const { container } = render(CapabilityControl, { cap: light(), detail: true });
  const color = container.querySelector('input[type=color]') as HTMLInputElement;
  await fireEvent.change(color, { target: { value: '#ff0000' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'set_color', args: { rgb: '#ff0000' }, confirm: false });
});

test('Licht ohne detail: bisherige Regler mit Text', () => {
  render(CapabilityControl, { cap: light() });
  expect(screen.getByText('Helligkeit: 70 %')).toBeTruthy();
  expect(screen.getByText('Farbtemperatur: 2700 K')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Warm' })).toBeNull();
});

// ---- Medien ----

const BASIC = ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume', 'mute', 'shuffle', 'repeat', 'select_source'];
const player = (over: Partial<Capability> & { reported?: unknown } = {}) =>
  cap({
    type: 'media_player',
    display_type: 'media_player',
    commands: BASIC,
    attributes: { source_list: ['Spotify', 'Radio'] },
    reported: { on: true, playing: true, media_title: 'Weightless', media_artist: 'Marconi Union', position: 84, duration: 483, volume: 28, muted: false, shuffle: false, repeat: 'all', source: 'Spotify' },
    ...over
  });

test('Medien: Kopf, Fortschritt mit Zeiten, Symbol-Tasten in einer Reihe', async () => {
  const { container } = render(CapabilityControl, { cap: player(), detail: true, deviceName: 'Sonos Wohnzimmer' });
  expect(screen.getByText('Weightless')).toBeTruthy();
  expect(screen.getByText('Marconi Union')).toBeTruthy();
  expect(screen.getByText('Sonos Wohnzimmer · Spotify')).toBeTruthy();
  expect(screen.getByText('1:24')).toBeTruthy();
  expect(screen.getByText('8:03')).toBeTruthy();
  expect(container.querySelector('.m-cover.placeholder')).toBeTruthy(); // keine Bild-URL: Platzhalter
  const row = screen.getByRole('group', { name: 'Wiedergabe' });
  const names = [...row.querySelectorAll('button')].map((b) => b.getAttribute('aria-label'));
  expect(names).toEqual(['Zufall', 'Zurück', 'Pause', 'Weiter', 'Wiederholen: Alle']);
  await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].name).toBe('pause');
});

test('Medien: Zufall und Wiederholen zeigen ihren Zustand per aria-pressed', async () => {
  render(CapabilityControl, { cap: player(), detail: true });
  expect(screen.getByRole('button', { name: 'Zufall' }).getAttribute('aria-pressed')).toBe('false');
  expect(screen.getByRole('button', { name: 'Wiederholen: Alle' }).getAttribute('aria-pressed')).toBe('true');
  await fireEvent.click(screen.getByRole('button', { name: 'Zufall' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'shuffle', args: { shuffle: true }, confirm: false });
  await fireEvent.click(screen.getByRole('button', { name: 'Wiederholen: Alle' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent()[1].args).toEqual({ mode: 'one' });
});

test('Medien: Cover nur mit Bild-URL des Geräts', () => {
  const { container } = render(CapabilityControl, { cap: player({ reported: { on: true, media_title: 'X', media_image_url: 'https://example.org/c.jpg' } }), detail: true });
  const img = container.querySelector('img.m-cover') as HTMLImageElement;
  expect(img.getAttribute('src')).toBe('https://example.org/c.jpg');
  expect(container.querySelector('.m-cover.placeholder')).toBeNull();
});

test('Medien: Lautstärke mit Stumm-Taste, Regler und Prozent', async () => {
  render(CapabilityControl, { cap: player(), detail: true });
  expect(screen.getByText('28 %')).toBeTruthy();
  expect((screen.getByRole('slider', { name: 'Lautstärke' }) as HTMLInputElement).value).toBe('28');
  await fireEvent.click(screen.getByRole('button', { name: 'Stummschalten' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toEqual({ name: 'mute', args: { muted: true }, confirm: false });
  // Quelle bleibt eine Auswahl.
  expect(screen.getByRole('combobox', { name: 'Quelle' })).toBeTruthy();
});

test('Medien: nur Tasten, die das Gerät kann', () => {
  render(CapabilityControl, { cap: player({ commands: ['turn_on', 'turn_off', 'play', 'pause'] }), detail: true });
  const row = screen.getByRole('group', { name: 'Wiedergabe' });
  expect([...row.querySelectorAll('button')].map((b) => b.getAttribute('aria-label'))).toEqual(['Pause']);
  expect(screen.queryByRole('button', { name: 'Stummschalten' })).toBeNull();
  expect(screen.queryByRole('slider')).toBeNull();
});

// ---- Sensor ----

const sensor = (reported: unknown = { value: 23.4, unit: '°C' }) =>
  cap({ type: 'sensor', display_type: 'temperature', reported: reported as Record<string, unknown> });
const points = (vals: number[]) => vals.map((v, i) => ({ ts: new Date(Date.UTC(2026, 11, 15, i)).toISOString(), availability: 'available', reported: { value: v } }));

test('Sensor: Verlauf mit Tief/Hoch, wenn Option an', async () => {
  hist.cachedHistory.mockResolvedValue(points([21, 24.6, 20.9, 23.4]));
  render(CapabilityControl, { cap: sensor(), detail: true, history: true });
  expect(await screen.findByTestId('sensor-history')).toBeTruthy();
  expect(hist.cachedHistory).toHaveBeenCalledWith('c1', '24h');
  expect(screen.getByText('Tief 20,9 °C · Hoch 24,6 °C')).toBeTruthy();
  expect(screen.getByText('Letzte 24 Stunden')).toBeTruthy();
  expect(screen.getByRole('img').getAttribute('aria-label')).toContain('Tief 20,9 °C');
});

test('Sensor: zuletzt gemeldet', async () => {
  hist.cachedHistory.mockResolvedValue(points([1, 2]));
  const c = sensor();
  c.state.reported_at = new Date().toISOString();
  render(CapabilityControl, { cap: c, detail: true, history: true });
  expect(await screen.findByText(/Zuletzt gemeldet: /)).toBeTruthy();
});

test('Sensor: Option aus oder nicht numerisch fragt nichts ab', () => {
  render(CapabilityControl, { cap: sensor(), detail: true, history: false });
  cleanup();
  render(CapabilityControl, { cap: sensor({ value: 'moderate' }), detail: true, history: true });
  expect(hist.cachedHistory).not.toHaveBeenCalled();
  expect(screen.queryByTestId('sensor-history')).toBeNull();
});

test('Sensor: Fehler, leerer Verlauf und ein einzelner Punkt zeigen nur den Wert', async () => {
  hist.cachedHistory.mockRejectedValueOnce(new Error('forbidden'));
  const a = render(CapabilityControl, { cap: sensor(), detail: true, history: true });
  await waitFor(() => expect(hist.cachedHistory).toHaveBeenCalledTimes(1));
  await Promise.resolve();
  expect(screen.queryByTestId('sensor-history')).toBeNull();
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.getByText('23,4 °C')).toBeTruthy();
  a.unmount();
  hist.cachedHistory.mockResolvedValueOnce([]);
  const b = render(CapabilityControl, { cap: sensor(), detail: true, history: true });
  await waitFor(() => expect(hist.cachedHistory).toHaveBeenCalledTimes(2));
  b.unmount();
  hist.cachedHistory.mockResolvedValueOnce(points([5]));
  render(CapabilityControl, { cap: sensor(), detail: true, history: true });
  await waitFor(() => expect(hist.cachedHistory).toHaveBeenCalledTimes(3));
  await Promise.resolve();
  expect(screen.queryByTestId('sensor-history')).toBeNull();
});
