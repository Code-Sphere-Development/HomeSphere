// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  absoluteStyle,
  addBaseMap,
  CONTEXT_GRACE_MS,
  isDark,
  resolveRequest,
  styleFile,
  watchDark,
  type BaseMapOptions,
  type GlEvent,
  type GlMap,
  type VectorKit,
  type VectorLayer
} from './basemap';
import type { Leaflet } from './leaflet';

describe('styleFile', () => {
  it('names the style by theme and language, English for others', () => {
    expect(styleFile(false, 'de')).toBe('/map/style-light-de.json');
    expect(styleFile(true, 'en')).toBe('/map/style-dark-en.json');
    expect(styleFile(true, 'fr')).toBe('/map/style-dark-en.json');
    expect(styleFile(false, '../x')).toBe('/map/style-light-en.json');
  });
});

describe('theme', () => {
  afterEach(() => document.documentElement.removeAttribute('data-theme'));

  it('follows the attribute; auto follows the system setting', () => {
    document.documentElement.setAttribute('data-theme', 'dark');
    expect(isDark()).toBe(true);
    document.documentElement.setAttribute('data-theme', 'light');
    expect(isDark()).toBe(false);
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('dark'), addEventListener() {}, removeEventListener() {} }));
    document.documentElement.setAttribute('data-theme', 'auto');
    expect(isDark()).toBe(true);
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    expect(isDark()).toBe(false);
    vi.unstubAllGlobals();
  });

  it('reports changes of the attribute, only real changes, until stopped', async () => {
    document.documentElement.setAttribute('data-theme', 'light');
    const seen: boolean[] = [];
    const stop = watchDark((d) => seen.push(d));
    document.documentElement.setAttribute('data-theme', 'dark');
    await Promise.resolve();
    await new Promise((r) => setTimeout(r, 0));
    document.documentElement.setAttribute('data-theme', 'dark');
    document.documentElement.setAttribute('data-theme', 'light');
    await new Promise((r) => setTimeout(r, 0));
    expect(seen).toEqual([true, false]);
    stop();
    document.documentElement.setAttribute('data-theme', 'dark');
    await new Promise((r) => setTimeout(r, 0));
    expect(seen).toEqual([true, false]);
  });
});

describe('resolveRequest', () => {
  const origin = 'http://hs.test:8080';
  it('makes the core paths absolute', () => {
    expect(resolveRequest('/api/v1/map/vector/3/1/2.mvt', origin)).toEqual({ url: origin + '/api/v1/map/vector/3/1/2.mvt' });
    expect(resolveRequest(origin + '/api/v1/map/tilejson.json', origin).url).toBe(origin + '/api/v1/map/tilejson.json');
    expect(resolveRequest('blob:http://hs.test:8080/x', origin).url).toBe('blob:http://hs.test:8080/x');
  });
  it('never lets another host through', () => {
    for (const u of ['https://vector.openstreetmap.org/x.mvt', '//evil.example/x', 'http://hs.test:8080.evil.example/x', 'ftp://x/y', 'http://hs.test:8081/x']) {
      expect(resolveRequest(u, origin).url.startsWith('data:'), u).toBe(true);
    }
  });
});

describe('absoluteStyle', () => {
  it('makes glyphs, sprites and the source address absolute and keeps the braces', () => {
    const origin = 'http://hs.test';
    const out = absoluteStyle(
      {
        version: 8,
        glyphs: '/api/v1/map/glyphs/{fontstack}/{range}.pbf',
        sprite: [{ id: 'base', url: '/api/v1/map/sprites/base' }],
        sources: { s: { type: 'vector', url: '/api/v1/map/tilejson.json' } },
        layers: []
      },
      origin
    );
    expect(out.glyphs).toBe('http://hs.test/api/v1/map/glyphs/{fontstack}/{range}.pbf');
    expect(out.sprite).toEqual([{ id: 'base', url: 'http://hs.test/api/v1/map/sprites/base' }]);
    expect(out.sources).toEqual({ s: { type: 'vector', url: 'http://hs.test/api/v1/map/tilejson.json' } });
    expect(out.layers).toEqual([]);
  });
});

// ---------------------------------------------------------------- the base map

class FakeRaster {
  handlers = new Map<string, () => void>();
  removed = false;
  added = false;
  constructor(public url: string) {}
  on(ev: string, fn: () => void) {
    this.handlers.set(ev, fn);
    return this;
  }
  addTo() {
    this.added = true;
    return this;
  }
  remove() {
    this.removed = true;
    return this;
  }
}

class FakeGl implements GlMap {
  handlers = new Map<string, (e: GlEvent) => void>();
  styles: Record<string, unknown>[] = [];
  on(type: string, fn: (e: GlEvent) => void) {
    this.handlers.set(type, fn);
  }
  setStyle(s: Record<string, unknown>) {
    this.styles.push(s);
  }
  emit(type: string, e: GlEvent = {}) {
    this.handlers.get(type)?.(e);
  }
}

class FakeLayer implements VectorLayer {
  container = document.createElement('div');
  gl = new FakeGl();
  added = false;
  removed = false;
  constructor(public style: Record<string, unknown>) {}
  addTo() {
    this.added = true;
  }
  remove() {
    this.removed = true;
  }
  getContainer() {
    return this.container;
  }
  glMap() {
    return this.gl;
  }
}

function setup(over: Partial<BaseMapOptions> = {}, opts: { refuseGl?: boolean; fetchFails?: boolean } = {}) {
  const rasters: FakeRaster[] = [];
  const layers: FakeLayer[] = [];
  const L = { tileLayer: (url: string) => (rasters.push(new FakeRaster(url)), rasters[rasters.length - 1]) } as unknown as Leaflet;
  const kit: VectorKit = {
    layer(style) {
      const l = new FakeLayer(style);
      if (opts.refuseGl)
        l.addTo = () => {
          throw new Error('no context');
        };
      layers.push(l);
      return l;
    }
  };
  const fetched: string[] = [];
  const events = { modes: [] as string[], problems: [] as boolean[] };
  const o: BaseMapOptions = {
    vector: true,
    rasterUrl: '/api/v1/map/tiles/{z}/{x}/{y}.png',
    dark: false,
    language: 'de',
    reducedMotion: false,
    onMode: (m) => events.modes.push(m),
    onTileProblem: (p) => events.problems.push(p),
    loadKit: async () => kit,
    fetchJson: async (url) => {
      fetched.push(url);
      if (opts.fetchFails) throw new Error('HTTP 502');
      return { version: 8, glyphs: '/g/{fontstack}/{range}.pbf', sources: {}, layers: [], file: url };
    },
    webgl2: () => true,
    ...over
  };
  const base = addBaseMap(L, {} as never, o);
  return { base, rasters, layers, fetched, events };
}

const settle = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};

describe('addBaseMap', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('draws the image tiles when the vector map is not wanted', async () => {
    const t = setup({ vector: false });
    await settle();
    expect(t.rasters.map((r) => r.url)).toEqual(['/api/v1/map/tiles/{z}/{x}/{y}.png']);
    expect(t.layers).toHaveLength(0);
    expect(t.fetched).toHaveLength(0);
    expect(t.events.modes).toEqual(['raster']);
  });

  it('draws the image tiles without WebGL 2', async () => {
    const t = setup({ webgl2: () => false });
    await settle();
    expect(t.rasters).toHaveLength(1);
    expect(t.layers).toHaveLength(0);
    expect(t.events.modes).toEqual(['raster']);
  });

  it('draws the vector map: style of the theme and language, hidden from assistive technology', async () => {
    const t = setup({ dark: true, language: 'en' });
    await settle();
    expect(t.fetched).toEqual(['/map/style-dark-en.json']);
    expect(t.layers).toHaveLength(1);
    expect(t.layers[0].added).toBe(true);
    expect(t.layers[0].container.getAttribute('aria-hidden')).toBe('true');
    expect(t.rasters).toHaveLength(0);
    expect(t.events.modes).toEqual(['vector']);
    // The style's addresses are absolute.
    expect(t.layers[0].style.glyphs).toBe(location.origin + '/g/{fontstack}/{range}.pbf');
  });

  it.each([
    ['the kit cannot be loaded', { loadKit: () => Promise.reject(new Error('offline')) }, {}],
    ['the style cannot be loaded', {}, { fetchFails: true }],
    ['the browser refuses the WebGL context', {}, { refuseGl: true }]
  ])('falls back to the image tiles when %s', async (_n, over, o) => {
    const t = setup(over as Partial<BaseMapOptions>, o);
    await settle();
    expect(t.rasters).toHaveLength(1);
    expect(t.events.modes).toEqual(['raster']);
    if (t.layers[0]) expect(t.layers[0].removed).toBe(true);
  });

  it('falls back when the TileJSON cannot be loaded, but not for other errors', async () => {
    const t = setup();
    await settle();
    const gl = t.layers[0].gl;
    gl.emit('error', { error: { url: 'http://x/api/v1/map/glyphs/a/0-255.pbf', status: 404 } });
    gl.emit('error', { tile: {}, error: { status: 502 } });
    expect(t.rasters).toHaveLength(0);
    gl.emit('error', { error: { url: 'http://x/api/v1/map/tilejson.json', status: 502 } });
    expect(t.rasters).toHaveLength(1);
    expect(t.layers[0].removed).toBe(true);
    expect(t.events.modes).toEqual(['vector', 'raster']);
  });

  it('does not fall back for a TileJSON error after the map has loaded', async () => {
    const t = setup();
    await settle();
    const gl = t.layers[0].gl;
    gl.emit('load');
    gl.emit('error', { error: { url: 'http://x/api/v1/map/tilejson.json' } });
    expect(t.rasters).toHaveLength(0);
  });

  it('reports tiles that do not arrive, and that they arrive again', async () => {
    const t = setup();
    await settle();
    const gl = t.layers[0].gl;
    gl.emit('error', { tile: {} });
    expect(t.events.problems).toEqual([]);
    gl.emit('error', { tile: {} });
    expect(t.events.problems).toEqual([true]);
    gl.emit('data', { dataType: 'source', sourceDataType: 'content', tile: {} });
    expect(t.events.problems).toEqual([true, false]);
  });

  it('switches to the image tiles when the WebGL context stays lost, not when it comes back', async () => {
    const t = setup();
    await settle();
    const gl = t.layers[0].gl;
    gl.emit('webglcontextlost');
    vi.advanceTimersByTime(CONTEXT_GRACE_MS - 100);
    gl.emit('webglcontextrestored');
    vi.advanceTimersByTime(CONTEXT_GRACE_MS * 2);
    expect(t.rasters).toHaveLength(0);
    gl.emit('webglcontextlost');
    vi.advanceTimersByTime(CONTEXT_GRACE_MS + 1);
    expect(t.rasters).toHaveLength(1);
    expect(t.layers[0].removed).toBe(true);
    expect(t.events.modes).toEqual(['vector', 'raster']);
  });

  it('loads a new style when theme or language change, only the newest answer counts', async () => {
    const t = setup();
    await settle();
    expect(t.layers[0].gl.styles).toHaveLength(0);
    t.base.setLook(false, 'de'); // unchanged
    await settle();
    expect(t.layers[0].gl.styles).toHaveLength(0);
    t.base.setLook(true, 'de');
    t.base.setLook(true, 'en');
    await settle();
    const styles = t.layers[0].gl.styles;
    expect(styles.map((s) => s.file)).toEqual(['/map/style-dark-en.json']);
  });

  it('keeps the old look when the new style cannot be loaded', async () => {
    let fail = false;
    const t = setup({
      fetchJson: async (url) => {
        if (fail) throw new Error('offline');
        return { version: 8, layers: [], sources: {}, file: url };
      }
    });
    await settle();
    fail = true;
    t.base.setLook(true, 'de');
    await settle();
    expect(t.layers[0].gl.styles).toHaveLength(0);
    expect(t.rasters).toHaveLength(0);
  });

  it('frees everything on remove', async () => {
    const t = setup();
    await settle();
    t.layers[0].gl.emit('webglcontextlost');
    t.base.remove();
    vi.advanceTimersByTime(CONTEXT_GRACE_MS * 2);
    expect(t.layers[0].removed).toBe(true);
    expect(t.rasters).toHaveLength(0); // the pending fallback was cancelled
    const r = setup({ vector: false });
    await settle();
    r.base.remove();
    expect(r.rasters[0].removed).toBe(true);
  });

  it('does not build a layer when removed while loading', async () => {
    const t = setup();
    t.base.remove();
    await settle();
    expect(t.layers).toHaveLength(0);
    expect(t.rasters).toHaveLength(0);
  });
});
