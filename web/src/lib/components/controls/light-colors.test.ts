import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';

// happy-dom has no layout and does not apply scoped component styles: guard the stylesheets at the source.
const read = (p: string) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('light detail dialog: bar and power button use the colour of a lit light tile (blue), not amber', () => {
  const css = read('./LightControl.svelte').split('<style>')[1];
  expect(css).toContain('--light-on: var(--color-tile-blue)');
  expect(css).toContain('--light-on-text: var(--color-tile-icon)');
  expect(css).not.toMatch(/var\(--color-on(-text)?\)/);
});

test('tile name: proper hyphenation for a word that does not fit, hard break only as last resort, two lines at most', () => {
  const css = read('../../widgets/builtin/TileBody.svelte').split('<style>')[1];
  const start = css.indexOf('.name {');
  const name = css.slice(start, css.indexOf('}', start));
  expect(name).toContain('hyphens: auto');
  expect(name).toContain('overflow-wrap: anywhere');
  expect(name).toContain('line-clamp: 2');
});
