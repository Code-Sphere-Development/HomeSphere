import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from 'vitest';

// The Fundament variable names are gone (Task 12): every use is a --color-* token.
const OLD = /var\(--(bg|surface|text|muted|accent|accent-text|danger|warn|notice-bg|border|focus)(?![\w-])/;
const DEF = /^\s*--(bg|surface|text|muted|accent|accent-text|danger|warn|notice-bg|border|focus)\s*:/m;

function* files(dir: string): Generator<string> {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === '.svelte-kit') continue;
    const p = join(dir, name);
    if (statSync(p).isDirectory()) yield* files(p);
    else if (/\.(svelte|css|ts|js|html)$/.test(name) && !name.endsWith('.test.ts')) yield p;
  }
}

test('no old Fundament variable names remain in web/src and the plugin pages', () => {
  const pluginUIs = readdirSync('../plugins')
    .map((p) => join('../plugins', p, 'ui'))
    .filter((p) => statSync(p, { throwIfNoEntry: false })?.isDirectory());
  expect(pluginUIs.length).toBeGreaterThan(0);
  const bad = [...files('src'), ...pluginUIs.flatMap((d) => [...files(d)])].filter((f) => {
    const s = readFileSync(f, 'utf8');
    return OLD.test(s) || DEF.test(s);
  });
  expect(bad).toEqual([]);
});
