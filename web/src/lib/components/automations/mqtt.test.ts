// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Harness from './Harness.svelte';

const json = () => JSON.parse(screen.getByTestId('json').textContent!);

beforeEach(() => locale.set('de'));

describe('MQTT publish editor', () => {
  test('topic, payload, quality of service, format and retain', async () => {
    render(Harness, { kind: 'action', initial: { type: 'mqtt_publish', topic: '', payload: '' } });
    await fireEvent.input(screen.getByLabelText(/^Topic/), { target: { value: 'wall/light' } });
    await fireEvent.input(screen.getByLabelText(/^Inhalt/), { target: { value: 'on' } });
    await fireEvent.change(screen.getByLabelText('Zustellung (QoS)'), { target: { value: '1' } });
    await fireEvent.click(screen.getByLabelText(/Als „retained“ speichern/));
    expect(json()).toEqual({ type: 'mqtt_publish', topic: 'wall/light', payload: 'on', qos: 1, retain: true });
    await fireEvent.change(screen.getByLabelText('Format'), { target: { value: 'json' } });
    expect(json().format).toBe('json');
    // The defaults are not written.
    await fireEvent.change(screen.getByLabelText('Zustellung (QoS)'), { target: { value: '0' } });
    await fireEvent.change(screen.getByLabelText('Format'), { target: { value: 'text' } });
    await fireEvent.click(screen.getByLabelText(/Als „retained“ speichern/));
    expect(json()).toEqual({ type: 'mqtt_publish', topic: 'wall/light', payload: 'on' });
  });

  test('the placeholder help inserts into the payload, not into a title', async () => {
    render(Harness, { kind: 'action', initial: { type: 'mqtt_publish', topic: 'a/b', payload: '{"d":"' } });
    await fireEvent.click(screen.getByLabelText('{device} einfügen'));
    expect(json().payload).toBe('{"d":" {device}');
    expect(json().body).toBeUndefined();
  });
});
