import { describe, expect, it } from 'vitest';
import { capParts, lightParts } from './capParts';

const ALL = ['turn_on', 'turn_off', 'set_brightness', 'set_color_temp', 'set_color'];

describe('lightParts', () => {
  it('lists the parts in order: on/off, brightness, colour temperature, colour', () => {
    expect(lightParts(ALL, { color_temp: 3000, color: '#ff0000' }, false)).toEqual(['power', 'brightness', 'color_temp', 'color']);
  });
  it('only offers what the device has commands for', () => {
    expect(lightParts(['turn_on', 'turn_off'], {}, false)).toEqual(['power']);
    expect(lightParts(['turn_on', 'turn_off', 'set_brightness'], {}, false)).toEqual(['power', 'brightness']);
    expect(lightParts(['set_brightness'], {}, false)).toEqual(['brightness']);
    expect(lightParts([], {}, false)).toEqual([]);
  });
  it('needs a reported value for colour temperature and colour, except in a group', () => {
    expect(lightParts(ALL, {}, false)).toEqual(['power', 'brightness']);
    expect(lightParts(ALL, {}, true)).toEqual(['power', 'brightness', 'color_temp', 'color']);
  });
  it('is only for lights', () => {
    expect(capParts('switch', ALL, {}, false)).toEqual([]);
    expect(capParts('light', ['turn_on'], {}, false)).toEqual(['power']);
  });
});
