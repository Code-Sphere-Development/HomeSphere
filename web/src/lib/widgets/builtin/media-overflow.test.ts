import { describe, expect, it } from 'vitest';
import card from './MediaCard.svelte?raw';
import remote from './MediaRemote.svelte?raw';

// happy-dom does no layout, so the guard is on the stylesheet: a grid with an
// implicit `auto` column is as wide as the longest <option> of a select, which
// made the card scroll sideways (measured in Chrome: 839 px in a 380 px card).
describe.each([
  ['MediaCard', card],
  ['MediaRemote', remote]
])('%s keeps its content inside the card', (_name, src) => {
  it('lays out in a shrinkable column', () => {
    expect(src).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\)/);
  });
  it('limits selects to the card width', () => {
    expect(src).toMatch(/\.field select\s*\{[^}]*max-width:\s*100%/);
    expect(src).toMatch(/\.field\s*\{[^}]*min-width:\s*0/);
  });
});
