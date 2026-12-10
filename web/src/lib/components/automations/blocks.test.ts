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
