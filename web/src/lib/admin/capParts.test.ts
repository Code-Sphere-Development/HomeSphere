import { describe, expect, it } from 'vitest';
import { capParts, lightParts } from './capParts';

const ALL = ['turn_on', 'turn_off', 'set_brightness', 'set_color_temp', 'set_color'];

describe('lightParts', () => {
  it('lists the parts in order: on/off, brightness, colour temperature, colour', () => {
    expect(lightParts(ALL)).toEqual(['power', 'brightness', 'color_temp', 'color']);
  });
  it('only offers what the device has commands for', () => {
    expect(lightParts(['turn_on', 'turn_off'])).toEqual(['power']);
    expect(lightParts(['turn_on', 'turn_off', 'set_brightness'])).toEqual(['power', 'brightness']);
    expect(lightParts(['set_brightness'])).toEqual(['brightness']);
    expect(lightParts([])).toEqual([]);
    expect(lightParts(['set_effect'])).toEqual([]);
  });
  it('a light that only offers toggle still has its on/off row', () => {
    expect(lightParts(['toggle'])).toEqual(['power']);
  });
  it('is only for lights', () => {
    expect(capParts('switch', ALL)).toEqual([]);
    expect(capParts('light', ['turn_on'])).toEqual(['power']);
  });
});
