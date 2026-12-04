// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { RegisteredWidget } from '$lib/widgets/registry';
import { getWidget } from '$lib/widgets/registry';
import '$lib/widgets/builtin';
import WidgetSettings, { type WidgetSettingsChange } from './WidgetSettings.svelte';

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
const capOf = (id: string, name: string) => ({
  id,
  device_id: `d-${id}`,
  key: 'main',
  name: '',
  type: 'sensor',
  display_type: 'presence',
  security_relevant: false,
  require_pin: false,
  confirms_state: false,
  attributes: {},
  level: 'view',
  state: { availability: 'available', reported: { value: 'home' }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands: [],
  _n: name
});

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => json({ devices: [{ id: 'd-p', name: 'Anwesenheit', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [capOf('p', 'x')] }] }))
  );
});
afterEach(() => vi.unstubAllGlobals());

function open(widget: Record<string, unknown>, onapply: (c: WidgetSettingsChange) => void) {
  const entry = getWidget('text') as RegisteredWidget;
  return render(WidgetSettings, { props: {
    widget: { type: 'text', w: 2, h: 1, ...widget },
    spec: entry.spec,
    title: 'Text',
    target: '',
    broken: null,
    typeChoices: [entry],
    sections: [{ id: 's1', title: 'A' }],
    sectionId: 's1',
    onapply,
    onremove: () => {},
    oncancel: () => {}
  } });
}

test('the visibility condition is set and handed over with the change', async () => {
  const onapply = vi.fn();
  open({}, onapply);
  await fireEvent.click(screen.getByLabelText('Nur anzeigen, wenn eine Bedingung erfüllt ist'));
  await waitFor(() => expect(screen.getByText('Anwesenheit')).toBeTruthy());
  await fireEvent.change(screen.getByLabelText('Gerät / Wert'), { target: { value: 'p' } });
  await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: 'home' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Übernehmen' }));
  expect(onapply).toHaveBeenCalledOnce();
  expect(onapply.mock.calls[0][0].visibleIf).toEqual({ capability_id: 'p', op: 'eq', value: 'home' });
});

test('an existing condition can be removed again', async () => {
  const onapply = vi.fn();
  open({ visible_if: { capability_id: 'p', op: 'gt', value: 3 } }, onapply);
  expect((screen.getByLabelText('Nur anzeigen, wenn eine Bedingung erfüllt ist') as HTMLInputElement).checked).toBe(true);
  await fireEvent.click(screen.getByLabelText('Nur anzeigen, wenn eine Bedingung erfüllt ist'));
  await fireEvent.click(screen.getByRole('button', { name: 'Übernehmen' }));
  expect(onapply.mock.calls[0][0].visibleIf).toBeNull();
});

test('a numeric comparison with text is refused (no condition handed over)', async () => {
  const onapply = vi.fn();
  open({ visible_if: { capability_id: 'p', op: 'gt', value: 3 } }, onapply);
  await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: 'warm' } });
  expect(screen.getByRole('alert').textContent).toContain('Zahl');
  await fireEvent.click(screen.getByRole('button', { name: 'Übernehmen' }));
  expect(onapply.mock.calls[0][0].visibleIf).toBeNull();
});
