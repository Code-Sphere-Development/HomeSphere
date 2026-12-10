// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Harness from './Harness.svelte';

const opts = (sel: HTMLElement) => Array.from(sel.querySelectorAll('option'));
const json = () => JSON.parse(screen.getByTestId('json').textContent!);

beforeEach(() => locale.set('de'));

describe('trigger id and trigger condition editors', () => {
  test('a trigger gets an id (and loses it when emptied)', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'interval', minutes: 5 } });
    await fireEvent.input(screen.getByLabelText(/^Kennung/), { target: { value: 'morgens' } });
    expect(json()).toEqual({ type: 'interval', minutes: 5, id: 'morgens' });
    await fireEvent.input(screen.getByLabelText(/^Kennung/), { target: { value: '' } });
    expect(json()).toEqual({ type: 'interval', minutes: 5 });
  });

  test("the trigger condition offers the ids of the rule's triggers", async () => {
    render(Harness, { kind: 'condition', initial: { type: 'trigger', ids: [] }, triggerIds: ['oben', 'unten'] });
    await fireEvent.click(screen.getByLabelText('unten'));
    await fireEvent.click(screen.getByLabelText('oben'));
    expect(json()).toEqual({ type: 'trigger', ids: ['oben', 'unten'] });
    await fireEvent.click(screen.getByLabelText('unten'));
    expect(json()).toEqual({ type: 'trigger', ids: ['oben'] });
  });

  test('a state rule cannot pick the trigger condition', () => {
    render(Harness, { kind: 'condition', initial: { type: 'state' }, ruleKind: 'state' });
    expect(opts(screen.getByLabelText('Art')).map((o) => o.value)).not.toContain('trigger');
  });
});

describe('switching automations editors', () => {
  const AUTOS = [
    { id: 'r1', name: 'Anwesenheit Küche' },
    { id: 'r2', name: 'Nachtmodus' }
  ];

  test('the action picks rules and on / off / toggle', async () => {
    render(Harness, { kind: 'action', initial: { type: 'automation', automation_ids: [], enabled: false }, automations: AUTOS });
    await fireEvent.click(screen.getByLabelText('Nachtmodus'));
    expect(json()).toEqual({ type: 'automation', automation_ids: ['r2'], enabled: false });
    await fireEvent.click(screen.getByLabelText('Anwesenheit Küche'));
    expect(json().automation_ids).toEqual(['r1', 'r2']);
    await fireEvent.change(screen.getByLabelText('Aktion'), { target: { value: 'toggle' } });
    expect(json()).toEqual({ type: 'automation', automation_ids: ['r1', 'r2'], toggle: true });
    await fireEvent.change(screen.getByLabelText('Aktion'), { target: { value: 'on' } });
    expect(json()).toEqual({ type: 'automation', automation_ids: ['r1', 'r2'], enabled: true });
  });

  test('a deleted rule stays listed as unknown', async () => {
    render(Harness, { kind: 'action', initial: { type: 'automation', automation_ids: ['gone'], enabled: true }, automations: AUTOS });
    expect(screen.getByLabelText('unbekannt (gone)')).toBeTruthy();
  });

  test('the condition asks whether rules are on or off', async () => {
    render(Harness, { kind: 'condition', initial: { type: 'automation_active', automation_ids: ['r1'] }, automations: AUTOS });
    await fireEvent.change(screen.getByLabelText('Ist'), { target: { value: 'off' } });
    expect(json()).toEqual({ type: 'automation_active', automation_ids: ['r1'], enabled: false });
    await fireEvent.change(screen.getByLabelText('Ist'), { target: { value: 'on' } });
    expect(json()).toEqual({ type: 'automation_active', automation_ids: ['r1'] });
  });
});
