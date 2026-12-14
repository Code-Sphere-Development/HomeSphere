import { describe, expect, it } from 'vitest';
import { capParts, lightParts, mediaParts } from './capParts';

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

const FULLMEDIA = ['turn_on', 'turn_off', 'previous', 'play', 'pause', 'next', 'shuffle', 'repeat', 'mute', 'set_volume', 'select_source', 'play_media', 'send_key'];
const ATTRS = { source_list: ['TV'], media_list: [{ id: 'p1', name: 'Mix' }] };

describe('mediaParts', () => {
  it('lists the parts in order', () => {
    expect(mediaParts(FULLMEDIA, ATTRS)).toEqual(['power', 'now', 'transport', 'shuffle', 'repeat', 'mute', 'volume', 'source', 'media', 'remote']);
  });
  it('comes only from the offered commands', () => {
    expect(mediaParts(['turn_on', 'turn_off', 'set_volume'])).toEqual(['power', 'now', 'volume']);
    expect(mediaParts(['pause'])).toEqual(['now', 'transport']);
    expect(mediaParts([])).toEqual(['now']);
  });
  it('source and playlist need entries as well', () => {
    expect(mediaParts(['select_source', 'play_media'], {})).toEqual(['now']);
    expect(mediaParts(['select_source', 'play_media'], { source_list: [], media_list: [] })).toEqual(['now']);
    expect(mediaParts(['select_source', 'play_media'], ATTRS)).toEqual(['now', 'source', 'media']);
    expect(mediaParts(['select_source'], ATTRS)).toEqual(['now', 'source']);
  });
  it('a player with only send_key has now playing and remote', () => {
    expect(capParts('media_player', ['send_key'])).toEqual(['now', 'remote']);
  });
});
