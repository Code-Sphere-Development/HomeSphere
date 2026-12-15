import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';

// The shell's stylesheet lives in +layout.svelte; happy-dom does not compute it, so the rule is checked in the source.
const layout = readFileSync(new URL('./+layout.svelte', import.meta.url), 'utf8');
const rule = (selector: string) => {
  const start = layout.indexOf(`${selector} {`);
  expect(start, `${selector} is defined`).toBeGreaterThan(-1);
  return layout.slice(start, layout.indexOf('}', start));
};

test('hub lists (/admin, /settings) are narrow but start at the left edge like every other page, not centred', () => {
  const hub = rule(':global(.hub-page)');
  expect(hub).toMatch(/max-width:\s*44rem/);
  expect(hub).not.toMatch(/margin-inline:\s*auto/);
  expect(hub).not.toMatch(/margin(-inline)?(-start)?:[^;]*\bauto\b/);
});

test('the back link and the page title share the content edge: neither is indented or centred by the shell', () => {
  const back = rule('.back');
  // the back link only pulls its chevron optically (a few pixels) to the left, it has no auto margin
  expect(back).not.toMatch(/\bauto\b/);
  const title = rule(':global(.page-title)');
  expect(title).not.toMatch(/\bauto\b/);
  expect(rule(':global(.page-head)')).not.toMatch(/\bauto\b/);
});
