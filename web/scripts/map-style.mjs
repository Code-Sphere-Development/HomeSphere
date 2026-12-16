// The style of the vector map (MapLibre style JSON), built with the
// VersaTiles style builder and the colours of Home Assistant's map (see
// src/lib/map/ha-palette.json and THIRD_PARTY.md). It runs at build time
// (see map-style-plugin.mjs): the builder is not part of the app, the app
// loads the finished style of the theme and the language it needs.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { osm } from '@versatiles/style';

const palette = JSON.parse(readFileSync(new URL('../src/lib/map/ha-palette.json', import.meta.url), 'utf8'));

/** Label languages the style is built for (the languages of the interface). */
export const LANGUAGES = ['de', 'en'];

/** The address the core serves the files of the map at (see internal/maptiles). */
export const MAP_PATH = '/api/v1/map';

/** A style as the browser loads it: `light` or `dark`, labels in `language`. */
export function mapStyle(dark, language) {
  if (!LANGUAGES.includes(language)) throw new Error(`no map style for the language ${language}`);
  const style = osm({
    theme: dark ? 'colorful-dark' : 'colorful',
    colors: dark ? palette.dark : palette.light,
    text: { language },
    // The Leaflet map drives the view: flat, and no sky behind the globe.
    projection: 'mercator',
    sky: false,
    urls: {
      // Paths of the core's own proxy; the browser makes them absolute (the
      // worker that loads the tiles cannot resolve a relative address).
      base: '',
      osm: `${MAP_PATH}/tilejson.json`,
      glyphsPattern: `${MAP_PATH}/glyphs/{fontstack}/{range}.pbf`,
      sprite: [{ id: 'base', url: `${MAP_PATH}/sprites/base` }]
    }
  });
  const sources = Object.values(style.sources);
  if (sources.length !== 1) {
    // Any other source would be an address the browser must not load.
    throw new Error(`the map style has ${sources.length} sources, expected one`);
  }
  return style;
}

/**
 * Writes the styles (`style-light-de.json`, ...) into dir: they are served as
 * static files of the app and fetched when a map is on screen.
 */
export function writeMapStyles(dir) {
  mkdirSync(dir, { recursive: true });
  for (const language of LANGUAGES) {
    for (const dark of [false, true]) {
      writeFileSync(join(dir, `style-${dark ? 'dark' : 'light'}-${language}.json`), JSON.stringify(mapStyle(dark, language)));
    }
  }
}
