import { describe, expect, it } from 'vitest';
import { stripRoom } from './room-name';

describe('stripRoom', () => {
  it.each([
    ['Klimasensor Wohnzimmer', 'Wohnzimmer', 'Klimasensor'],
    ['Heizkörper Schlafzimmer', 'Schlafzimmer', 'Heizkörper'],
    ['Wohnzimmer Stehlampe', 'Wohnzimmer', 'Stehlampe'],
    ['Klimasensor wohnzimmer', 'Wohnzimmer', 'Klimasensor'],
    ['Klimasensor – Bad', 'Bad', 'Klimasensor'],
    ['Klimasensor - Bad', 'Bad', 'Klimasensor'],
    ['Klimasensor-Bad', 'Bad', 'Klimasensor'],
    ['Bad - Spiegel', 'Bad', 'Spiegel'],
    ['Küche Deckenlicht', 'KÜCHE', 'Deckenlicht']
  ])('%s in %s -> %s', (name, room, out) => expect(stripRoom(name, room)).toBe(out));

  it('keeps the full name when nothing would be left', () => {
    expect(stripRoom('Wohnzimmer', 'Wohnzimmer')).toBe('Wohnzimmer');
    expect(stripRoom('Bad -', 'Bad')).toBe('Bad -');
  });
  it('leaves names without the room alone', () => {
    expect(stripRoom('Stehlampe', 'Wohnzimmer')).toBe('Stehlampe');
    expect(stripRoom('Heizkörper Küche', 'Bad')).toBe('Heizkörper Küche');
  });
  it('does not cut inside a word', () => {
    expect(stripRoom('Badlampe', 'Bad')).toBe('Badlampe');
    expect(stripRoom('Lampenbad', 'Bad')).toBe('Lampenbad');
    expect(stripRoom('Dachbad Sensor', 'Bad')).toBe('Dachbad Sensor');
  });
  it('takes the room off only once, at the end first', () => {
    expect(stripRoom('Bad Lampe Bad', 'Bad')).toBe('Bad Lampe');
  });
  it('ignores an empty room', () => {
    expect(stripRoom('Lampe Bad', '')).toBe('Lampe Bad');
    expect(stripRoom('Lampe Bad', null)).toBe('Lampe Bad');
  });
});
