import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, test } from 'vitest';
import { BACKGROUND_PRESETS } from '$lib/dashboards';
import { applyTheme, isTheme, resolveTheme } from './theme';

describe('resolveTheme', () => {
  test('client beats user beats auto', () => {
    expect(resolveTheme()).toBe('auto');
    expect(resolveTheme(null, null)).toBe('auto');
    expect(resolveTheme('dark')).toBe('dark');
    expect(resolveTheme('dark', null)).toBe('dark');
    expect(resolveTheme('dark', 'light')).toBe('light');
    expect(resolveTheme(undefined, 'light')).toBe('light');
    // An explicit "auto" on the client is its own choice, too.
    expect(resolveTheme('dark', 'auto')).toBe('auto');
  });

  test('unknown values count as not set', () => {
    expect(resolveTheme('blue' as never, 'x' as never)).toBe('auto');
    expect(isTheme('light') && isTheme('dark') && isTheme('auto')).toBe(true);
    expect(isTheme('')).toBe(false);
  });
});

test('applyTheme sets data-theme on the root element', () => {
  const attrs: Record<string, string> = {};
  const root = { setAttribute: (k: string, v: string) => (attrs[k] = v) } as unknown as HTMLElement;
  applyTheme('dark', root);
  expect(attrs['data-theme']).toBe('dark');
  applyTheme('auto', root);
  expect(attrs['data-theme']).toBe('auto');
});

// --- token contrast (WCAG 2.x) ------------------------------------------------

/** The custom properties of the first rule whose selector list matches. */
function block(css: string, selector: RegExp): Record<string, string> {
  const m = selector.exec(css);
  if (!m) throw new Error(`no rule ${selector}`);
  const body = css.slice(m.index + m[0].length, css.indexOf('}', m.index));
  const out: Record<string, string> = {};
  for (const d of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) out[d[1]] = d[2].trim();
  return out;
}

function luminance(hex: string): number {
  const m = /^#([0-9a-f]{6})$/i.exec(hex);
  if (!m) throw new Error(`not a #rrggbb colour: ${hex}`);
  const [r, g, b] = [0, 2, 4].map((i) => {
    const c = parseInt(m[1].slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// Read from disk: Vitest does not hand CSS imports (not even ?raw) to tests.
const tokens = readFileSync(new URL('./tokens.css', import.meta.url), 'utf8');

const light = block(tokens, /:root\s*\{/);
const dark = block(tokens, /:root\[data-theme='dark'\]\s*\{/);
const darkAuto = block(tokens, /:root\[data-theme='auto'\],\s*:root:not\(\[data-theme\]\)\s*\{/);

const pairs: [string, string][] = [
  ['--color-text', '--color-bg'],
  ['--color-text', '--color-surface'],
  ['--color-text', '--color-surface-raised'],
  ['--color-text-muted', '--color-bg'],
  ['--color-text-muted', '--color-surface'],
  ['--color-text-muted', '--color-surface-raised'],
  ['--color-text', '--color-surface-sunken'],
  ['--color-text-muted', '--color-surface-sunken'],
  ['--color-on-text', '--color-on'],
  ['--color-accent-text', '--color-accent'],
  ['--color-text', '--color-accent-soft'],
  ['--color-text-muted', '--color-accent-soft'],
  ['--color-text', '--color-on-soft'],
  ['--color-text-muted', '--color-on-soft'],
  ['--color-accent', '--color-bg'],
  ['--color-accent', '--color-surface-raised'],
  ['--color-accent', '--color-accent-soft'],
  ['--color-ok', '--color-bg'],
  ['--color-warn', '--color-bg'],
  ['--color-problem', '--color-bg'],
  ['--color-ok', '--color-surface-raised'],
  ['--color-warn', '--color-surface-raised'],
  ['--color-problem', '--color-surface-raised']
];

describe.each([
  ['light', light],
  ['dark', dark]
])('%s theme', (_, theme) => {
  test.each(pairs)('%s on %s meets WCAG AA (4.5:1)', (fg, bg) => {
    expect(contrast(theme[fg], theme[bg])).toBeGreaterThanOrEqual(4.5);
  });

  test.each(['--color-warn', '--color-problem', '--color-accent'])('%s as text on surface meets AA', (fg) => {
    expect(contrast(theme[fg], theme['--color-surface'])).toBeGreaterThanOrEqual(4.5);
  });
});

describe.each([
  ['light', light],
  ['dark', dark]
])('%s theme: one colour for "on"', (name, theme) => {
  const blue = (hex: string) => {
    const [r, , b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
    return b - r;
  };
  test('"on" and the accent are the same blue (no amber, no petrol)', () => {
    expect(theme['--color-on']).toBe(theme['--color-accent']);
    expect(theme['--color-on-text']).toBe(theme['--color-accent-text']);
    expect(theme['--color-on-soft']).toBe(theme['--color-accent-soft']);
    expect(blue(theme['--color-on'])).toBeGreaterThan(60);
  });
  test('the focus ring differs from the accent and holds 3:1 on the page and on cards', () => {
    expect(theme['--color-focus']).not.toBe(theme['--color-accent']);
    expect(contrast(theme['--color-focus'], theme['--color-bg'])).toBeGreaterThanOrEqual(3);
    expect(contrast(theme['--color-focus'], theme['--color-surface-raised'])).toBeGreaterThanOrEqual(3);
  });
  test('the "on" border of a tile is defined (3:1 on a dark card; light cards rely on fill and text)', () => {
    expect(theme['--color-on-border']).toMatch(/^#[0-9a-f]{6}$/i);
    if (name === 'dark') expect(contrast(theme['--color-on-border'], theme['--color-surface-raised'])).toBeGreaterThanOrEqual(3);
  });
  test('warn, problem and ok are not blue', () => {
    for (const n of ['--color-warn', '--color-problem', '--color-ok']) expect(blue(theme[n]), n).toBeLessThan(60);
  });
});

const TILES = ['blue', 'green', 'violet', 'cyan', 'orange', 'pink', 'red', 'indigo', 'slate', 'teal', 'amber', 'yellow'];

describe.each([
  ['light', light],
  ['dark', dark]
])('%s theme: icon tiles', (_, theme) => {
  // A graphic (the white symbol on its tile) needs 3:1 (WCAG 1.4.11).
  test.each(TILES)('white symbol on --color-tile-%s meets 3:1', (tone) => {
    expect(contrast(theme['--color-tile-icon'], theme[`--color-tile-${tone}`])).toBeGreaterThanOrEqual(3);
  });
});

describe.each([
  ['light', light],
  ['dark', dark]
])('%s theme: dashboard backgrounds', (_, theme) => {
  // Section labels and the title stand on the background itself: muted text stays readable on every stop.
  test.each([...BACKGROUND_PRESETS])('--dash-bg-%s is a gradient that keeps muted text at AA', (id) => {
    const value = theme[`--dash-bg-${id}`];
    expect(value, id).toMatch(/gradient\(/);
    const stops = value.match(/#[0-9a-f]{6}/gi) ?? [];
    expect(stops.length).toBeGreaterThanOrEqual(2);
    for (const c of stops) expect(contrast(theme['--color-text-muted'], c), c).toBeGreaterThanOrEqual(4.5);
  });
});

test('every tile tone named in the Verwaltung and settings lists exists', async () => {
  const { ADMIN_AREAS } = await import('$lib/admin/sections');
  const { SETTINGS_SECTIONS } = await import('$lib/components/settings/sections');
  const tones = [...ADMIN_AREAS.flatMap((a) => [a.tone, ...a.pages.map((p) => p.tone)]), ...SETTINGS_SECTIONS.map((s) => s.tone)].filter(Boolean) as string[];
  expect(tones.length).toBeGreaterThan(10);
  for (const tone of tones) {
    expect(light[tone], `${tone} (light)`).toBeTruthy();
    expect(dark[tone], `${tone} (dark)`).toBeTruthy();
  }
});

test('"auto" in a dark system uses exactly the dark colours', () => {
  expect(darkAuto).toEqual(dark);
  expect(Object.keys(dark).length).toBeGreaterThan(10);
});

test('every binding token is defined', () => {
  const names = [
    ...['bg', 'surface', 'surface-raised', 'text', 'text-muted', 'accent', 'accent-text', 'on', 'on-text'].map(
      (n) => `--color-${n}`
    ),
    ...['warn', 'problem', 'border', 'focus', 'on-soft', 'on-border', 'accent-soft'].map((n) => `--color-${n}`),
    ...[1, 2, 3, 4, 5, 6].map((n) => `--space-${n}`),
    ...['s', 'm', 'l'].map((n) => `--radius-${n}`),
    '--shadow-1',
    '--shadow-2',
    ...['s', 'm', 'l', 'xl'].map((n) => `--font-size-${n}`),
    '--tile-row',
    '--tile-gap'
  ];
  for (const n of names) expect(light[n], n).toBeTruthy();
});

/** The UI sources: web/src and the plugins' pages. */
function* uiFiles(dir: string): Generator<string> {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === '.svelte-kit') continue;
    const p = join(dir, name);
    if (statSync(p).isDirectory()) yield* uiFiles(p);
    else if (/\.(svelte|css|ts|js|html)$/.test(name) && !name.endsWith('.test.ts')) yield p;
  }
}

test('every --color-* token used in the UI is defined in light and dark', () => {
  const pluginUIs = readdirSync('../plugins')
    .map((p) => join('../plugins', p, 'ui'))
    .filter((p) => statSync(p, { throwIfNoEntry: false })?.isDirectory());
  const used = new Set<string>();
  for (const f of [...uiFiles('src'), ...pluginUIs.flatMap((d) => [...uiFiles(d)])]) {
    for (const m of readFileSync(f, 'utf8').matchAll(/var\((--color-[\w-]+)/g)) used.add(m[1]);
  }
  expect(used.size).toBeGreaterThan(5);
  for (const n of used) {
    expect(light[n], `${n} (light)`).toBeTruthy();
    expect(dark[n], `${n} (dark)`).toBeTruthy();
  }
});
