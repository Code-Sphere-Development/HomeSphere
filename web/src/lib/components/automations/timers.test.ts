// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Harness from './Harness.svelte';

const json = () => JSON.parse(screen.getByTestId('json').textContent!);
const TIMERS = [
  { id: 't1', name: 'Waschmaschine' },
  { id: 't2', name: 'Ei' }
];

beforeEach(() => locale.set('de'));

describe('timer editors', () => {
  test('the trigger picks a timer', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'timer_finished', timer_id: '' }, timers: TIMERS });
    const select = screen.getByLabelText('Timer') as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(['– wählen –', 'Ei', 'Waschmaschine']); // by name
    await fireEvent.change(select, { target: { value: 't1' } });
    expect(json()).toEqual({ type: 'timer_finished', timer_id: 't1' });
  });

  test('a deleted timer stays listed as unknown', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'timer_finished', timer_id: 'gone' }, timers: TIMERS });
    const select = screen.getByLabelText('Timer') as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toContain('unbekannt (gone)');
    expect(select.value).toBe('gone');
  });

  test('the action starts with an optional duration; only start takes one', async () => {
    render(Harness, { kind: 'action', initial: { type: 'timer', timer_id: 't1', action: 'start' }, timers: TIMERS });
    // hours, minutes and seconds at once
    await fireEvent.input(screen.getByLabelText('Dauer: Stunden'), { target: { value: '1' } });
    await fireEvent.input(screen.getByLabelText('Dauer: Minuten'), { target: { value: '30' } });
    expect(json()).toEqual({ type: 'timer', timer_id: 't1', action: 'start', seconds: 5400 });
    await fireEvent.change(screen.getByLabelText('Aktion'), { target: { value: 'pause' } });
    expect(json()).toEqual({ type: 'timer', timer_id: 't1', action: 'pause' }); // the duration is dropped
    expect(screen.queryByLabelText('Dauer: Minuten')).toBeNull();
    await fireEvent.change(screen.getByLabelText('Aktion'), { target: { value: 'finish' } });
    expect(json().action).toBe('finish');
  });

  test('the condition asks for idle, running or paused', async () => {
    render(Harness, { kind: 'condition', initial: { type: 'timer', timer_id: 't2', to: 'active' }, timers: TIMERS });
    await fireEvent.change(screen.getByLabelText('Ist'), { target: { value: 'paused' } });
    expect(json()).toEqual({ type: 'timer', timer_id: 't2', to: 'paused' });
  });

  test('availability and health triggers can wait', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'availability', capability_id: '', to: 'unavailable' } });
    await fireEvent.input(screen.getByLabelText('Muss anhalten für'), { target: { value: '30' } });
    await fireEvent.change(screen.getByLabelText('Muss anhalten für: Einheit'), { target: { value: 'minutes' } });
    expect(json()).toEqual({ type: 'availability', capability_id: '', to: 'unavailable', for_seconds: 1800 });
    await fireEvent.input(screen.getByLabelText('Muss anhalten für'), { target: { value: '0' } });
    expect(json().for_seconds).toBeUndefined();
  });
});
