// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { analyze } from '$lib/admin/schema';
import { cap, deviceOf, userDesk } from '$lib/desk-fixtures';
import { locale } from '$lib/i18n';
import { deviceChoices } from '$lib/widgets/choices';
import specs from '$lib/widgets/builtin-specs.json';
import CapabilityControl from './CapabilityControl.svelte';

let fetchMock: ReturnType<typeof vi.fn>;
const calls = () => fetchMock.mock.calls.map(([url, init]) => ({ url: String(url), body: JSON.parse((init as RequestInit).body as string) }));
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

test('Details: der Schreibtisch hat dieselben Bedienelemente wie das große Widget', async () => {
  const caps = userDesk();
  render(CapabilityControl, { cap: caps[0], detail: true, siblings: caps, deviceName: 'Schreibtisch' });
  expect(screen.getByRole('slider', { name: 'Zielhöhe' }).getAttribute('aria-valuetext')).toBe('72 cm');
  for (const name of ['Hoch', 'Stopp', 'Runter', 'Sitzen · 72', 'Stehen · 121,5']) expect(screen.getByRole('button', { name })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Sitzen · 72' }).getAttribute('aria-pressed')).toBe('true');
});

test('Details: Position und Hoch gehen über den Befehlsweg der jeweiligen Fähigkeit', async () => {
  const caps = userDesk();
  render(CapabilityControl, { cap: caps[0], detail: true, siblings: caps, deviceName: 'Schreibtisch' });
  await fireEvent.click(screen.getByRole('button', { name: 'Stehen · 121,5' }));
  await vi.waitFor(() => expect(calls()).toHaveLength(1));
  expect(calls()[0].url).toContain(`/capabilities/${encodeURIComponent(caps[2].id)}/command`);
  expect(calls()[0].body).toMatchObject({ name: 'set_value', args: { value: 121.5 } });
  await fireEvent.click(screen.getByRole('button', { name: 'Hoch' }));
  await vi.waitFor(() => expect(calls()).toHaveLength(2));
  expect(calls()[1].url).toContain(`/capabilities/${encodeURIComponent(caps[0].id)}/command`);
  expect(calls()[1].body).toMatchObject({ name: 'open' });
});

test('Details: nur lesen zeigt die Werte ohne Bedienung; ein anderes Cover bleibt wie es war', () => {
  const caps = userDesk();
  render(CapabilityControl, { cap: caps[0], detail: true, siblings: caps, readOnly: true });
  expect(screen.queryByRole('button', { name: 'Hoch' })).toBeNull();
  expect(screen.queryByRole('button', { name: /Stehen/ })).toBeNull();
  cleanup();
  const shade = cap('cover', 'shade', 'cover', 'Rollo', { position: 30 }, ['open', 'close', 'stop', 'set_position']);
  render(CapabilityControl, { cap: shade, detail: true, siblings: [shade] });
  expect(screen.getByRole('button', { name: 'Öffnen' })).toBeTruthy();
  expect(screen.queryByRole('slider', { name: 'Zielhöhe' })).toBeNull();
});

test('Widget-Editor: Auswahlfelder für Höhe, Zielhöhe und Positionen mit „Automatisch“ und „Keine“', () => {
  const caps = userDesk();
  const choices = deviceChoices([deviceOf(caps)]);
  expect(choices['length-sensor-capability'].map((c) => c.label)).toEqual(['Keine', 'Schreibtisch: Tisch Position']);
  // Numbers with a length unit: target and the two stored positions.
  expect(choices['length-number-capability'].map((c) => c.value)).toEqual(['none', caps[3].id, caps[4].id, caps[2].id]);
  const spec = (specs as { type: string; config_schema: object }[]).find((s) => s.type === 'desk')!;
  const fields = analyze(spec.config_schema, {}, choices)!;
  const height = fields.find((f) => f.name === 'height_capability_id')!;
  expect(height.kind).toBe('enum');
  expect(height.emptyLabel).toBe('Automatisch');
  expect(height.enumValues[0]).toBe('none');
  expect(fields.filter((f) => /^position_\d_capability_id$/.test(f.name))).toHaveLength(4);
  expect(fields.find((f) => f.name === 'position_1_name')?.kind).toBe('string');
});
