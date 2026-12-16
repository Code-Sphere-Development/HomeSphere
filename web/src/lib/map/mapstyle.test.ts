import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { LANGUAGES, MAP_PATH, mapStyle } from '../../../scripts/map-style.mjs';
import { STYLE_LANGUAGES, styleFile } from './basemap';
import de from '../i18n/de.json';
import en from '../i18n/en.json';
import palette from './ha-palette.json';

// The styles are built at build time (scripts/map-style.mjs); these tests
// build them the same way and check what the browser relies on.
describe('map style', () => {
  const cases = LANGUAGES.flatMap((l) => [false, true].map((dark) => ({ dark, l })));

  it.each(cases)('is complete and names only the core ($l, dark: $dark)', ({ dark, l }) => {
    const style = mapStyle(dark, l);
    const json = JSON.stringify(style);
    expect(style.layers.length).toBeGreaterThan(100);
    // One source, the core's TileJSON; glyphs and sprites of the core.
    expect(Object.values(style.sources).map((s) => s.url)).toEqual([`${MAP_PATH}/tilejson.json`]);
    expect(style.glyphs).toBe(`${MAP_PATH}/glyphs/{fontstack}/{range}.pbf`);
    expect(style.sprite).toEqual([{ id: 'base', url: `${MAP_PATH}/sprites/base` }]);
    // No address of another server is loaded (the metadata names a licence page, nothing is fetched from it).
    const addresses = (json.match(/"(?:https?:)?\/\/[^"]+"/g) ?? []).filter((a) => !a.includes('creativecommons.org'));
    expect(addresses).toEqual([]);
    // The core's proxy serves only these font files.
    const fonts = new Set(style.layers.flatMap((x) => (x.layout?.['text-font'] as string[] | undefined) ?? []));
    expect([...fonts].every((f) => /^[A-Za-z0-9_-]+$/.test(f))).toBe(true);
  });

  it('paints with the palette of the theme', () => {
    for (const dark of [false, true]) {
      const bg = mapStyle(dark, 'de').layers.find((x) => x.id === 'background');
      const want = (dark ? palette.dark : palette.light).background; // #rrggbb
      const rgb = [1, 3, 5].map((i) => parseInt(want.slice(i, i + 2), 16));
      expect(bg?.paint?.['background-color']).toBe(`rgb(${rgb.join(',')})`);
    }
    expect(palette.light.land).not.toBe(palette.dark.land);
  });

  it('writes the labels in the language of the interface', () => {
    for (const l of LANGUAGES) {
      const labels = JSON.stringify(mapStyle(false, l).layers.filter((x) => x.id.startsWith('label-')).map((x) => x.layout?.['text-field']));
      expect(labels).toContain(`name_${l}`);
      for (const other of LANGUAGES.filter((x) => x !== l)) expect(labels).not.toContain(`name_${other}`);
    }
  });

  it('is built for every language of the interface and every file the browser asks for', () => {
    expect([...STYLE_LANGUAGES].sort()).toEqual([...LANGUAGES].sort());
    for (const l of Object.keys({ de, en })) expect(LANGUAGES).toContain(l);
    for (const l of LANGUAGES) for (const dark of [false, true]) expect(styleFile(dark, l)).toBe(`/map/style-${dark ? 'dark' : 'light'}-${l}.json`);
  });

  it('keeps the licence notice of the palette in THIRD_PARTY.md', () => {
    const doc = readFileSync(new URL('../../../../THIRD_PARTY.md', import.meta.url), 'utf8');
    expect(doc).toContain('ha-palette.json');
    expect(doc).toContain('Apache-2.0');
  });
});
