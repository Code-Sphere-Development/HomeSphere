// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { RegisteredWidget } from '$lib/widgets/registry';
import { getWidget } from '$lib/widgets/registry';
import '$lib/widgets/builtin';
import WidgetSettings, { type WidgetSettingsChange } from './WidgetSettings.svelte';

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
const state = (reported: unknown) => ({ availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false });
const cap = (id: string, type: string, display_type: string, reported: unknown, attributes: Record<string, unknown> = {}) => ({
  id,
  device_id: `d-${id}`,
  key: id,
  name: '',
  type,
  display_type,
  security_relevant: false,
  require_pin: false,
  confirms_state: true,
  attributes,
  level: 'control',
  state: state(reported),
  commands: []
});
const device = (name: string, c: ReturnType<typeof cap>) => ({ id: c.device_id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] });

const timerCap = cap('t1', 'select', 'select', { option: 'idle', duration: 60, remaining: 0 }, { options: ['idle', 'active', 'paused'] });
const switchCap = cap('s1', 'switch', 'switch', { on: false });
const tempCap = cap('n1', 'sensor', 'temperature', { value: 21.5, unit: '°C' }, { unit: '°C' });
const modeCap = cap('m1', 'select', 'select', { option: 'eco' }, { options: ['eco', 'comfort'] });
const doorCap = cap('d1', 'binary_sensor', 'door', { on: false });

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => json({ devices: [device('Timer', timerCap), device('Schalter', switchCap), device('Thermometer', tempCap), device('Modus', modeCap), device('Tür', doorCap)] }))
  );
});
afterEach(() => vi.unstubAllGlobals());

function open(type: string, widget: Record<string, unknown>, onapply: (c: WidgetSettingsChange) => void) {
  const entry = getWidget(type) as RegisteredWidget;
  return render(WidgetSettings, {
    props: { widget: { type, ...widget }, spec: entry.spec, title: 'X', target: '', broken: null, typeChoices: [entry], sections: [], sectionId: '', onapply, onremove: () => {}, oncancel: () => {} }
  });
}
const apply = () => fireEvent.click(screen.getByRole('button', { name: 'Übernehmen' }));
const valueSelect = () => screen.getByLabelText('Wert') as HTMLSelectElement;
const optionTexts = () => [...valueSelect().options].map((o) => o.textContent);

test('timer chip: the preset "only while the timer runs" sets capability, is and active', async () => {
  const onapply = vi.fn();
  open('info_timer', { capability_id: 't1' }, onapply);
  await fireEvent.click(await screen.findByRole('button', { name: 'Nur anzeigen, solange der Timer läuft' }));
  expect(valueSelect().value).toBe('active');
  expect(optionTexts()).toEqual(expect.arrayContaining(['läuft', 'pausiert', 'bereit']));
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 't1', op: 'eq', value: 'active' });
});

test('timer chip: the preset "running or paused" is "is not ready"', async () => {
  const onapply = vi.fn();
  open('info_timer', { capability_id: 't1' }, onapply);
  await fireEvent.click(await screen.findByRole('button', { name: 'Nur anzeigen, solange er läuft oder pausiert ist' }));
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 't1', op: 'ne', value: 'idle' });
});

test('a bound switch chip offers "only when on"; a number sensor offers no preset', async () => {
  const onapply = vi.fn();
  const first = open('info_value', { capability_id: 's1' }, onapply);
  await fireEvent.click(await screen.findByRole('button', { name: 'Nur anzeigen, wenn an' }));
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 's1', op: 'eq', value: 'on' });
  first.unmount();
  open('info_value', { capability_id: 'n1' }, vi.fn());
  await new Promise((r) => setTimeout(r, 30));
  expect(screen.queryByRole('group', { name: 'Schnellauswahl' })).toBeNull();
});

test('the value of a switch, a door and a select is chosen, not typed', async () => {
  open('text', { w: 2, h: 1, visible_if: { capability_id: 's1', op: 'eq', value: 'on' } }, vi.fn());
  await waitFor(() => expect(optionTexts()).toContain('aus'));
  await fireEvent.change(screen.getByLabelText('Gerät / Wert'), { target: { value: 'd1' } });
  await waitFor(() => expect(optionTexts()).toEqual(expect.arrayContaining(['offen', 'geschlossen'])));
  expect(valueSelect().value).toBe('on');
  await fireEvent.change(screen.getByLabelText('Gerät / Wert'), { target: { value: 'm1' } });
  await waitFor(() => expect(optionTexts()).toEqual(expect.arrayContaining(['eco', 'comfort'])));
});

test('a number sensor takes a number with its unit', async () => {
  const onapply = vi.fn();
  open('text', { w: 2, h: 1, visible_if: { capability_id: 'n1', op: 'gt', value: 20 } }, onapply);
  const input = (await screen.findByLabelText(/^Wert/)) as HTMLInputElement;
  await waitFor(() => expect((screen.getByLabelText(/^Wert/) as HTMLInputElement).type).toBe('number'));
  expect(screen.getByText('°C')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText(/^Wert/), { target: { value: '25' } });
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 'n1', op: 'gt', value: 25 });
  expect(input).toBeTruthy();
});

test('a stored free text value stays: unchanged it is handed back as it was', async () => {
  const onapply = vi.fn();
  open('text', { w: 2, h: 1, visible_if: { capability_id: 's1', op: 'eq', value: 'standby' } }, onapply);
  await waitFor(() => expect(valueSelect().value).toBe('standby'));
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 's1', op: 'eq', value: 'standby' });
});

test('"Other value" gives the free text field back', async () => {
  const onapply = vi.fn();
  open('text', { w: 2, h: 1, visible_if: { capability_id: 's1', op: 'eq', value: 'on' } }, onapply);
  await waitFor(() => expect(optionTexts()).toContain('Anderer Wert …'));
  await fireEvent.change(valueSelect(), { target: { value: '\u0000other' } });
  await waitFor(() => expect((screen.getByLabelText('Wert') as HTMLInputElement).type).toBe('text'));
  await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: 'sleeping' } });
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 's1', op: 'eq', value: 'sleeping' });
});

test('a chip hands its condition over with the change and can drop it again', async () => {
  const onapply = vi.fn();
  open('info_timer', { capability_id: 't1', visible_if: { capability_id: 't1', op: 'eq', value: 'active' } }, onapply);
  await fireEvent.click(screen.getByLabelText('Nur anzeigen, wenn eine Bedingung erfüllt ist'));
  await apply();
  expect(onapply.mock.calls[0][0].visibleIf).toBeNull();
});
