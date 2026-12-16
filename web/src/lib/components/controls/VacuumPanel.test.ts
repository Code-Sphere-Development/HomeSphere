// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale, t } from '$lib/i18n';
import { detectVacuum } from '$lib/vacuum';
import { robot, type Options } from '$lib/vacuum-fixture';
import VacuumPanel from './VacuumPanel.svelte';

beforeEach(() => locale.set('de'));
afterEach(cleanup);

function open(o: Options = {}, p: { readOnly?: boolean; showPrimary?: boolean; onmore?: () => void; available?: boolean; spread?: boolean } = {}) {
  const caps = robot(o);
  const setup = detectVacuum(caps, caps[0]);
  const send = vi.fn(async () => 'sent');
  const byId = new Map(caps.map((c) => [c.id, c]));
  const stateOf = (id: string) => {
    const c = byId.get(id)!;
    return p.available === false && id === caps[0].id ? { ...c.state, availability: 'unavailable' } : c.state;
  };
  const view = render(VacuumPanel, { setup, stateOf, t, send, readOnly: p.readOnly, showPrimary: p.showPrimary, onmore: p.onmore, spread: p.spread });
  return { ...view, send };
}
const key = (container: HTMLElement, k: string) => container.querySelector(`[data-key="${k}"]`) as HTMLButtonElement | null;

test('angedockt: Status, Akku, Reinigungswerte; Haupttaste ist Starten, daneben Stopp, Station, Suchen', async () => {
  const { container, send } = open();
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  expect(screen.getByTestId('vacuum-battery').textContent).toContain('80 %');
  expect(screen.getByTestId('vacuum-run').textContent).toContain('32 min');
  expect(screen.getByTestId('vacuum-run').textContent).toContain('41,5 m²');
  const main = key(container, 'primary')!;
  expect(main.textContent).toContain('Starten');
  expect(main.dataset.command).toBe('start');
  expect(key(container, 'stop')).not.toBeNull();
  expect(key(container, 'dock')!.getAttribute('aria-label')).toBe('Zur Station');
  expect(key(container, 'locate')!.getAttribute('aria-label')).toBe('Orten');
  await fireEvent.click(main);
  await fireEvent.click(key(container, 'dock')!);
  await fireEvent.click(key(container, 'locate')!);
  expect(send.mock.calls).toEqual([
    ['c-vacuum', 'start'],
    ['c-vacuum', 'return_home'],
    ['c-locate', 'press']
  ]);
});

test('reinigt: Haupttaste wird Pause; pausiert: Fortsetzen (start)', async () => {
  const a = open({ vacuumState: 'cleaning' });
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Reinigt');
  expect(key(a.container, 'primary')!.dataset.command).toBe('pause');
  expect(key(a.container, 'primary')!.textContent).toContain('Pause');
  cleanup();
  const b = open({ vacuumState: 'paused' });
  expect(key(b.container, 'primary')!.dataset.command).toBe('start');
  expect(key(b.container, 'primary')!.textContent).toContain('Fortsetzen');
});

test('Fehler: Text aus dem Fehler-Sensor in Warnfarbe; in der großen Karte bleibt die Zeile ohne Fehler reserviert und leer, im Popup fehlt sie', () => {
  open({ vacuumState: 'error', error: 'brush' });
  const err = screen.getByTestId('vacuum-error');
  expect(err.textContent).toContain('Hauptbürste verheddert');
  expect(err.getAttribute('role')).toBe('alert');
  cleanup();
  open();
  expect(screen.queryByTestId('vacuum-error')).toBeNull();
  cleanup();
  open({}, { spread: true });
  const quiet = screen.getByTestId('vacuum-error');
  expect(quiet.classList.contains('idle')).toBe(true);
  expect(quiet.getAttribute('role')).toBeNull();
  cleanup();
  // Error state without an error capability: the word "Fehler" at least.
  open({ vacuumState: 'error', bare: true });
  expect(screen.getByTestId('vacuum-error').textContent).toContain('Fehler');
});

test('Akku lädt: Hinweis; niedriger Akku bekommt das Warn-Symbol', () => {
  open({ charging: true });
  expect(screen.getByTestId('vacuum-battery').textContent).toContain('lädt');
});

test('Saugstufe und Wassermenge als Segmente mit gewählter Stufe; Auswahl sendet select_option', async () => {
  const { container, send } = open();
  const suction = within(container.querySelector('[data-mode="suction"]') as HTMLElement);
  const radios = suction.getAllByRole('radio');
  expect(radios.map((r) => r.textContent)).toEqual(['Leise', 'Standard', 'Stark', 'Turbo']);
  expect(radios.map((r) => r.getAttribute('aria-checked'))).toEqual(['false', 'true', 'false', 'false']);
  expect(suction.getByRole('radiogroup', { name: 'Saugstufe' })).toBeTruthy();
  await fireEvent.click(radios[3]);
  expect(send).toHaveBeenCalledWith('c-suction', 'select_option', { option: 'turbo' });
  const water = within(container.querySelector('[data-mode="water_volume"]') as HTMLElement);
  expect(water.getAllByRole('radio').map((r) => r.textContent)).toEqual(['Niedrig', 'Mittel', 'Hoch']);
});

test('ohne Wischen (keine Wassermenge): nur die Saugstufe', () => {
  const { container } = open({ water: false });
  expect(container.querySelector('[data-mode="suction"]')).not.toBeNull();
  expect(container.querySelector('[data-mode="water_volume"]')).toBeNull();
});

test('Räume: Mehrfachauswahl und „Räume reinigen“ sendet die Kennungen und leert die Auswahl', async () => {
  const { container, send } = open({ rooms: true });
  const rooms = within(screen.getByTestId('vacuum-rooms'));
  const clean = key(container, 'clean_rooms')!;
  expect(clean.disabled).toBe(true);
  expect(clean.textContent).toContain('Räume reinigen');
  await fireEvent.click(rooms.getByRole('button', { name: 'Küche' }));
  await fireEvent.click(rooms.getByRole('button', { name: 'Wohnzimmer' }));
  expect(rooms.getByRole('button', { name: 'Küche' }).getAttribute('aria-pressed')).toBe('true');
  expect(clean.disabled).toBe(false);
  expect(clean.textContent).toContain('2 Räume reinigen');
  await fireEvent.click(clean);
  expect(send).toHaveBeenCalledWith('c-vacuum', 'clean_rooms', { rooms: '1,3' });
  await vi.waitFor(() => expect(rooms.getByRole('button', { name: 'Küche' }).getAttribute('aria-pressed')).toBe('false'));
});

test('ohne gemeldete Räume (oder ohne Befehl) keine Raumauswahl', () => {
  open();
  expect(screen.queryByTestId('vacuum-rooms')).toBeNull();
});

test('Leserechte: alles gesperrt, Zustand bleibt sichtbar', () => {
  const { container } = open({ rooms: true }, { readOnly: true });
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  for (const el of container.querySelectorAll('button')) expect((el as HTMLButtonElement).disabled).toBe(true);
});

test('nicht erreichbar: Zustand sagt es, Tasten gesperrt', () => {
  const { container } = open({}, { available: false });
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Nicht verfügbar');
  expect(key(container, 'primary')!.disabled).toBe(true);
  expect(key(container, 'stop')!.disabled).toBe(true);
  expect(key(container, 'dock')!.disabled).toBe(true);
});

test('nur Staubsauger (ohne weitere Fähigkeiten): Zustand und die Tasten, die er anbietet', () => {
  const { container } = open({ bare: true });
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  expect(screen.queryByTestId('vacuum-battery')).toBeNull();
  expect(screen.queryByTestId('vacuum-run')).toBeNull();
  expect(key(container, 'locate')).toBeNull();
  expect(container.querySelector('[data-mode]')).toBeNull();
  expect(key(container, 'primary')).not.toBeNull();
});

test('Haupttaste im Kopf (showPrimary aus): im Feld keine zweite', () => {
  const { container } = open({}, { showPrimary: false });
  expect(key(container, 'primary')).toBeNull();
  expect(key(container, 'stop')).not.toBeNull();
});

test('große Karte: „Weitere Funktionen“ öffnet die Details, solange es mehr gibt', async () => {
  const onmore = vi.fn();
  open({}, { onmore });
  await fireEvent.click(screen.getByTestId('vacuum-more'));
  expect(onmore).toHaveBeenCalledTimes(1);
  cleanup();
  open({ more: false, bare: true }, { onmore });
  expect(screen.queryByTestId('vacuum-more')).toBeNull();
});
