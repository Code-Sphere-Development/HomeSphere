// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { CapRef } from '$lib/automations';
import Harness from './Harness.svelte';

const json = () => JSON.parse(screen.getByTestId('json').textContent!);
const cap = (id: string, label: string, type: string, commands: string[] = []): CapRef => ({
  id,
  label,
  deviceName: label,
  name: label,
  type,
  display_type: type,
  commands,
  attributes: {},
  security_relevant: false,
  require_pin: false
});
const CAPS = [cap('c-lamp', 'Lampe Flur', 'light', ['turn_on', 'turn_off', 'set_brightness']), cap('c-sw', 'Steckdose', 'switch', ['turn_on', 'turn_off'])];
const AREAS = [
  { id: 'a1', name: 'Küche', label: 'Erdgeschoss · Küche' },
  { id: 'a2', name: 'Bad', label: 'Obergeschoss · Bad' }
];
const opts = (sel: HTMLElement) => Array.from(sel.querySelectorAll('option')).map((o) => o.textContent);

beforeEach(() => locale.set('de'));

describe('brightness step editor', () => {
  test('a light, a step either way', async () => {
    render(Harness, { kind: 'action', initial: { type: 'brightness_step', capability_id: '', step: 10 }, caps: CAPS, areas: AREAS });
    // Only lights are offered.
    expect(opts(screen.getByLabelText('Gerät / Fähigkeit'))).toEqual(['– wählen –', 'Lampe Flur (Licht)']);
    await fireEvent.change(screen.getByLabelText('Gerät / Fähigkeit'), { target: { value: 'c-lamp' } });
    await fireEvent.input(screen.getByLabelText(/^Schritt/), { target: { value: '-25' } });
    expect(json()).toEqual({ type: 'brightness_step', capability_id: 'c-lamp', step: -25 });
    // The step stays within ±100 (an unreadable entry changes nothing).
    await fireEvent.input(screen.getByLabelText(/^Schritt/), { target: { value: '250' } });
    expect(json().step).toBe(100);
    await fireEvent.input(screen.getByLabelText(/^Schritt/), { target: { value: '' } });
    expect(json().step).toBe(100);
  });

  test('all lights of a room, rooms by floor', async () => {
    render(Harness, { kind: 'action', initial: { type: 'brightness_step', capability_id: 'c-lamp', step: 10 }, caps: CAPS, areas: AREAS });
    await fireEvent.change(screen.getByLabelText('Ziel'), { target: { value: 'room' } });
    expect(json()).toEqual({ type: 'brightness_step', area_id: '', step: 10 });
    expect(opts(screen.getByLabelText('Raum'))).toEqual(['– wählen –', 'Erdgeschoss · Küche', 'Obergeschoss · Bad']);
    await fireEvent.change(screen.getByLabelText('Raum'), { target: { value: 'a2' } });
    expect(json()).toEqual({ type: 'brightness_step', area_id: 'a2', step: 10 });
    await fireEvent.change(screen.getByLabelText('Ziel'), { target: { value: 'device' } });
    expect(json()).toEqual({ type: 'brightness_step', capability_id: '', step: 10 });
  });

  test('a room that is gone stays listed as unknown', () => {
    render(Harness, { kind: 'action', initial: { type: 'brightness_step', area_id: 'gone', step: 5 }, caps: CAPS, areas: AREAS });
    expect(opts(screen.getByLabelText('Raum'))).toContain('unbekannt (gone)');
  });
});

describe('command on the lights of a room', () => {
  test('switching to a room offers the light commands and their parameters', async () => {
    render(Harness, { kind: 'action', initial: { type: 'command', capability_id: 'c-sw', name: 'turn_off' }, caps: CAPS, areas: AREAS });
    await fireEvent.change(screen.getByLabelText('Ziel'), { target: { value: 'room' } });
    // The switch's command is a light command too, so it stays.
    expect(json()).toEqual({ type: 'command', area_id: '', name: 'turn_off' });
    await fireEvent.change(screen.getByLabelText('Raum'), { target: { value: 'a1' } });
    expect(opts(screen.getByLabelText('Name'))).toEqual(['Einschalten', 'Ausschalten', 'Umschalten', 'Helligkeit setzen', 'Farbtemperatur setzen', 'Farbe setzen']);
    await fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'set_brightness' } });
    await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: '40' } });
    expect(json()).toEqual({ type: 'command', area_id: 'a1', name: 'set_brightness', args: { value: 40 } });
  });

  test('back to a device starts a fresh command', async () => {
    render(Harness, { kind: 'action', initial: { type: 'command', area_id: 'a1', name: 'set_brightness', args: { value: 40 } }, caps: CAPS, areas: AREAS });
    await fireEvent.change(screen.getByLabelText('Ziel'), { target: { value: 'device' } });
    expect(json()).toEqual({ type: 'command', capability_id: '', name: '' });
  });
});
