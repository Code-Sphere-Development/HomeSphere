// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import type { Capability } from '$lib/devices';
import { locale } from '$lib/i18n';
import { deviceOf, robot, type Options } from '$lib/vacuum-fixture';
import type { CapState as WsCapState } from '$lib/ws';
import specs from './builtin-specs.json';
import Vacuum from './builtin/Vacuum.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { boundCapabilities, createHost, type HostDeps } from './host';
import { registerBuiltins } from './builtin';
import { createRegistry } from './registry';

function setup(o: Options = {}, p: Partial<WidgetProps> = {}) {
  const caps = robot(o);
  const device = deviceOf(caps);
  const bound = boundCapabilities({ type: 'vacuum', capability_id: caps[0].id }, [device]);
  const byId = new Map(caps.map((c) => [c.id, c]));
  const run = vi.fn(async () => 'sent' as const);
  const openDetails = vi.fn();
  const deps = { states: writable(new Map<string, WsCapState>()), state: (id: string) => byId.get(id)?.state, run, openDetails, openStream: () => null } as unknown as HostDeps;
  const props: WidgetProps = { config: {}, bound, size: { w: 4, h: 6 }, formFactor: 'phone', readOnly: false, host: createHost(bound, deps), ...p };
  return { props, run, openDetails, caps, bound };
}

beforeEach(() => locale.set('de'));
afterEach(cleanup);

test('das Widget erreicht die übrigen Fähigkeiten des Geräts, nur das Gerät des Staubsaugers', () => {
  const { bound, caps } = setup();
  expect(bound[0].cap.type).toBe('vacuum');
  expect(bound.length).toBe(caps.length);
  expect(boundCapabilities({ type: 'tile', capability_id: caps[0].id }, [deviceOf(caps)])).toHaveLength(1);
});

test('große Karte: Name, Status, Akku, Haupttaste und Auswahl; Befehle gehen über den Host', async () => {
  const { props, run, openDetails } = setup();
  const { container } = render(Vacuum, props);
  const card = screen.getByTestId('vacuum-card');
  expect(card.querySelector('header strong')!.textContent).toBe('Saugroboter');
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  expect(screen.getByTestId('vacuum-battery').textContent).toContain('80 %');
  await fireEvent.click(container.querySelector('[data-key="primary"]')!);
  await fireEvent.click(screen.getByRole('radio', { name: 'Turbo' }));
  await fireEvent.click(container.querySelector('[data-key="locate"]')!);
  expect(run.mock.calls.map((c) => c.slice(0, 3))).toEqual([
    ['c-vacuum', 'start', {}],
    ['c-suction', 'select_option', { option: 'turbo' }],
    ['c-locate', 'press', {}]
  ]);
  await fireEvent.click(screen.getByTestId('vacuum-more'));
  expect(openDetails).toHaveBeenCalledWith('c-vacuum');
});

test('große Karte: Räume nur mit gemeldeten Räumen; mit Wischen (Wassermenge) und ohne', () => {
  const a = setup({ rooms: true });
  render(Vacuum, a.props);
  expect(screen.getByTestId('vacuum-rooms')).toBeTruthy();
  expect(screen.getByRole('radiogroup', { name: 'Wassermenge' })).toBeTruthy();
  cleanup();
  render(Vacuum, setup({ water: false }).props);
  expect(screen.queryByTestId('vacuum-rooms')).toBeNull();
  expect(screen.queryByRole('radiogroup', { name: 'Wassermenge' })).toBeNull();
});

test('die Karte behält ihren Aufbau in jedem Zustand (gleiche Blöcke, nur die Haupttaste wechselt)', () => {
  const blocks = (o: Options) => {
    const { props } = setup(o);
    const { container, unmount } = render(Vacuum, props);
    const out = [...container.querySelectorAll('[data-testid="vacuum-panel"] > *')].map((e) => e.className.replace(/svelte-\S+|\bidle\b/g, '').trim() || e.tagName);
    unmount();
    return out;
  };
  const docked = blocks({});
  expect(blocks({ vacuumState: 'cleaning' })).toEqual(docked);
  expect(blocks({ vacuumState: 'error', error: 'brush' })).toEqual(docked);
  expect(blocks({ vacuumState: 'paused', charging: true })).toEqual(docked);
});

test('kleine Größen: Kachel mit Zustand und Akku; ab zwei Zeilen Start/Pause und Station', async () => {
  const one = setup({}, { size: { w: 2, h: 1 } });
  render(Vacuum, one.props);
  expect(screen.queryByTestId('vacuum-card')).toBeNull();
  expect(screen.getByText(/angedockt · 80 %/i)).toBeTruthy();
  expect(screen.queryByRole('button', { name: /Starten/ })).toBeNull();
  cleanup();

  const two = setup({}, { size: { w: 4, h: 2 } });
  const { container } = render(Vacuum, two.props);
  const main = container.querySelector('[data-command="start"]') as HTMLButtonElement;
  expect(main.textContent).toContain('Starten');
  await fireEvent.click(main);
  await fireEvent.click(screen.getByRole('button', { name: 'Zur Station' }));
  expect(two.run.mock.calls.map((c) => c.slice(0, 2))).toEqual([
    ['c-vacuum', 'start'],
    ['c-vacuum', 'return_home']
  ]);
  cleanup();

  // Cleaning: the same key pauses.
  const busy = setup({ vacuumState: 'cleaning' }, { size: { w: 4, h: 2 } });
  const again = render(Vacuum, busy.props);
  expect(again.container.querySelector('[data-command="pause"]')?.textContent).toContain('Pause');
});

test('nur Lesen: Kachel ohne Tasten, Karte mit gesperrten Tasten', () => {
  render(Vacuum, setup({}, { size: { w: 4, h: 2 }, readOnly: true }).props);
  expect(screen.queryByRole('button', { name: /Starten/ })).toBeNull();
  cleanup();
  const { container } = render(Vacuum, setup({}, { readOnly: true }).props);
  expect((container.querySelector('[data-key="primary"]') as HTMLButtonElement).disabled).toBe(true);
});

test('Spezifikation: vacuum ist ein Widget für Staubsauger, bis zur großen Karte, in der Registry', () => {
  const spec = (specs as unknown as { type: string; binding: string; display_types: string[]; sizes: { max: { w: number; h: number } } }[]).find((s) => s.type === 'vacuum')!;
  expect(spec.binding).toBe('capability');
  expect(spec.display_types).toEqual(['vacuum']);
  expect(spec.sizes.max.h).toBeGreaterThanOrEqual(12);
  const r = createRegistry();
  registerBuiltins(r);
  expect(r.getWidget('vacuum')?.spec.displayTypes).toEqual(['vacuum']);
  expect(r.listWidgets({ displayType: 'vacuum' }).map((w) => w.spec.type)).toContain('vacuum');
  expect(r.listWidgets({ displayType: 'light' }).map((w) => w.spec.type)).not.toContain('vacuum');
});

test('ein gespeichertes Kachel-Widget für den Staubsauger funktioniert unverändert', async () => {
  const { default: Tile } = await import('./builtin/Tile.svelte');
  const caps: Capability[] = robot({ bare: true });
  const bound: BoundCapability[] = [{ cap: caps[0], device: deviceOf(caps) }];
  const deps = { states: writable(new Map<string, WsCapState>()), state: () => caps[0].state, run: vi.fn(), openDetails: vi.fn(), openStream: () => null } as unknown as HostDeps;
  render(Tile, { config: {}, bound, size: { w: 2, h: 1 }, formFactor: 'phone', readOnly: false, host: createHost(bound, deps) } as WidgetProps);
  expect(screen.getByText(/angedockt/i)).toBeTruthy();
});
