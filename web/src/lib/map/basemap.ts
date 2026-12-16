import type { Map as LMap, TileLayer } from 'leaflet';
import type { Leaflet } from './leaflet';

/**
 * The background of the map: a vector map (MapLibre in a Leaflet layer, the
 * style comes with the app, the tiles through the core's proxy) or, where
 * that is not possible, the core's image tiles. The vector layer is the
 * first choice; it gives way to the image tiles when the browser has no
 * WebGL 2, the layer cannot be set up, the map's description cannot be
 * loaded or the WebGL context is lost for good.
 */

export type BaseMode = 'vector' | 'raster';

/** The labels languages the app ships styles for (see scripts/map-style.mjs). */
export const STYLE_LANGUAGES = ['de', 'en'] as const;

/** The file name of the style: theme and label language. */
export function styleFile(dark: boolean, language: string): string {
  const lang = (STYLE_LANGUAGES as readonly string[]).includes(language) ? language : 'en';
  return `/map/style-${dark ? 'dark' : 'light'}-${lang}.json`;
}

/** Whether the interface is dark: the theme attribute, or for "auto" the system setting. */
export function isDark(): boolean {
  const attr = document.documentElement.getAttribute('data-theme');
  if (attr === 'dark') return true;
  if (attr === 'light') return false;
  return typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: dark)').matches;
}

/** Calls cb with the new value whenever the theme changes (attribute or system setting); returns the stop function. */
export function watchDark(cb: (dark: boolean) => void): () => void {
  let last = isDark();
  const check = () => {
    const now = isDark();
    if (now !== last) {
      last = now;
      cb(now);
    }
  };
  const mo = new MutationObserver(check);
  mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  const mq = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null;
  mq?.addEventListener('change', check);
  return () => {
    mo.disconnect();
    mq?.removeEventListener('change', check);
  };
}

let webgl2: boolean | undefined;

/** WebGL 2 is needed (MapLibre 5 and newer); tested once, the probe context is released at once. */
export function supportsWebGL2(): boolean {
  if (webgl2 === undefined) {
    try {
      const ctx = document.createElement('canvas').getContext('webgl2');
      webgl2 = Boolean(ctx);
      ctx?.getExtension('WEBGL_lose_context')?.loseContext();
    } catch {
      webgl2 = false;
    }
  }
  return webgl2;
}

/**
 * MapLibre's workers cannot resolve a relative address, so the core's paths
 * are made absolute; nothing for another origin is ever requested (the style
 * names none, this is the second lock).
 */
export function resolveRequest(url: string, origin: string = location.origin): { url: string } {
  if (url.startsWith('/') && !url.startsWith('//')) return { url: origin + url };
  if (url.startsWith('data:') || url.startsWith('blob:') || url.startsWith(origin + '/')) return { url };
  return { url: 'data:application/octet-stream;base64,' };
}

/** The style as the map needs it: the addresses of the core made absolute (a sprite address must be). */
export function absoluteStyle(style: Record<string, unknown>, origin: string = location.origin): Record<string, unknown> {
  const abs = (u: unknown) => (typeof u === 'string' && u.startsWith('/') ? origin + u : u);
  const out = { ...style };
  out.glyphs = abs(style.glyphs);
  if (typeof style.sprite === 'string') out.sprite = abs(style.sprite);
  else if (Array.isArray(style.sprite)) out.sprite = style.sprite.map((s: { url: unknown }) => ({ ...s, url: abs(s.url) }));
  if (style.sources && typeof style.sources === 'object') {
    out.sources = Object.fromEntries(
      Object.entries(style.sources).map(([k, v]) => [k, v && typeof v === 'object' && 'url' in v ? { ...v, url: abs((v as { url: unknown }).url) } : v])
    );
  }
  return out;
}

/** What loading MapLibre yields (kept apart so tests can stand in for it). */
export interface VectorKit {
  /** Makes the layer; throws when the browser refuses the WebGL context. */
  layer(style: Record<string, unknown>, fadeDuration: number): VectorLayer;
}

/** The part of the Leaflet layer and the MapLibre map this module uses. */
export interface VectorLayer {
  addTo(map: LMap): unknown;
  remove(): unknown;
  getContainer(): HTMLElement;
  glMap(): GlMap;
}

export interface GlMap {
  setStyle(style: Record<string, unknown>): void;
  on(type: string, listener: (e: GlEvent) => void): void;
}

export interface GlEvent {
  error?: { status?: number; url?: string };
  tile?: unknown;
  sourceDataType?: string;
  dataType?: string;
}

const kitLoader = async (): Promise<VectorKit> => {
  // MapLibre, its style sheet, the adapter and the worker file are a chunk
  // of their own: nothing of them loads before a map is on screen. The worker
  // is a file of the app's own origin (a blob worker would need a CSP hole).
  const [, maplibre, adapter, worker] = await Promise.all([
    import('maplibre-gl/dist/maplibre-gl.css'),
    import('maplibre-gl'),
    import('@maplibre/maplibre-gl-leaflet'),
    import('maplibre-gl/dist/maplibre-gl-worker.mjs?url')
  ]);
  maplibre.setWorkerUrl(new URL(worker.default, location.href).href);
  return {
    layer(style, fadeDuration) {
      const l = adapter.maplibreGL({
        style: style as never,
        transformRequest: (url: string) => resolveRequest(url),
        fadeDuration
      });
      return {
        addTo: (m) => l.addTo(m),
        remove: () => l.remove(),
        getContainer: () => l.getContainer(),
        glMap: () => l.getMaplibreMap() as unknown as GlMap
      };
    }
  };
};

export interface BaseMapOptions {
  /** Draw the vector map if possible; otherwise the image tiles at `rasterUrl`. */
  vector: boolean;
  /** Address template of the core's image tile proxy. */
  rasterUrl: string;
  dark: boolean;
  /** Label language (the interface's). */
  language: string;
  reducedMotion: boolean;
  /** Which kind of background is shown now (also when it changes to the fallback). */
  onMode: (mode: BaseMode) => void;
  /** The tiles do not arrive (twice in a row); false again once one does. */
  onTileProblem: (problem: boolean) => void;
  /** Test hooks. */
  loadKit?: () => Promise<VectorKit>;
  fetchJson?: (url: string) => Promise<Record<string, unknown>>;
  webgl2?: () => boolean;
}

export interface BaseMap {
  /** The look changed (theme or label language). */
  setLook(dark: boolean, language: string): void;
  remove(): void;
}

/** How long a lost WebGL context may take to come back before the image tiles take over. */
export const CONTEXT_GRACE_MS = 2000;

const defaultFetchJson = async (url: string): Promise<Record<string, unknown>> => {
  const r = await fetch(url, { credentials: 'same-origin' });
  if (!r.ok) throw new Error(`style: HTTP ${r.status}`);
  return (await r.json()) as Record<string, unknown>;
};

/** Puts the background on the Leaflet map `map`; remove() takes it off and frees the WebGL context. */
export function addBaseMap(L: Leaflet, map: LMap, o: BaseMapOptions): BaseMap {
  let removed = false;
  let raster: TileLayer | null = null;
  let vec: { layer: VectorLayer; gl: GlMap } | null = null;
  let look = { dark: o.dark, language: o.language };
  let applied = '';
  let request = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const fetchJson = o.fetchJson ?? defaultFetchJson;

  const startRaster = () => {
    if (removed || raster) return;
    let failed = 0;
    raster = L.tileLayer(o.rasterUrl, { maxZoom: 19, updateWhenZooming: false, keepBuffer: 1, detectRetina: false });
    raster.on('tileerror', () => {
      if (++failed >= 2) o.onTileProblem(true);
    });
    raster.on('tileload', () => {
      failed = 0;
      o.onTileProblem(false);
    });
    raster.addTo(map);
    o.onMode('raster');
  };

  const stopVector = () => {
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', onVisible);
    const v = vec;
    vec = null;
    try {
      v?.layer.remove();
    } catch {
      // never fully added
    }
  };

  /** The vector layer cannot go on: the image tiles take over. */
  const fallBack = () => {
    if (removed || raster) return;
    stopVector();
    o.onTileProblem(false);
    startRaster();
  };

  let contextLost = false;
  const scheduleFallback = () => {
    clearTimeout(timer);
    // A hidden page loses its contexts and gets them back when it returns.
    if (!vec || document.hidden) return;
    timer = setTimeout(fallBack, CONTEXT_GRACE_MS);
  };
  function onVisible() {
    if (contextLost) scheduleFallback();
  }

  const styleFor = async (dark: boolean, language: string) => absoluteStyle(await fetchJson(styleFile(dark, language)));

  const startVector = async () => {
    const kit = await (o.loadKit ?? kitLoader)();
    const wanted = look;
    const style = await styleFor(wanted.dark, wanted.language);
    if (removed) return;
    const layer = kit.layer(style, o.reducedMotion ? 0 : 300);
    try {
      layer.addTo(map); // the layer builds the MapLibre map here: a refused WebGL context throws
    } catch (e) {
      try {
        layer.remove();
      } catch {
        // not added
      }
      throw e;
    }
    // The picture is decorative: the list next to the map is its text.
    layer.getContainer().setAttribute('aria-hidden', 'true');
    const gl = layer.glMap();
    vec = { layer, gl };
    applied = `${wanted.dark}|${wanted.language}`;
    o.onMode('vector');

    let loaded = false;
    let tileErrors = 0;
    gl.on('load', () => (loaded = true));
    gl.on('error', (e) => {
      if (e.tile) {
        if (++tileErrors >= 2) o.onTileProblem(true);
        return;
      }
      // The TileJSON is fetched once and not again: without it the map stays empty.
      if (!loaded && e.error?.url?.includes('/map/tilejson.json')) fallBack();
    });
    gl.on('data', (e) => {
      if (e.dataType === 'source' && e.sourceDataType === 'content' && e.tile) {
        tileErrors = 0;
        o.onTileProblem(false);
      }
    });
    gl.on('webglcontextlost', () => {
      contextLost = true;
      scheduleFallback();
    });
    gl.on('webglcontextrestored', () => {
      contextLost = false;
      clearTimeout(timer);
    });
    document.addEventListener('visibilitychange', onVisible);
    // The look may have changed while the style was loading.
    if (`${look.dark}|${look.language}` !== applied) setLook(look.dark, look.language);
  };

  function setLook(dark: boolean, language: string) {
    look = { dark, language };
    const key = `${dark}|${language}`;
    if (!vec || key === applied) return;
    const mine = ++request;
    styleFor(dark, language)
      .then((style) => {
        // Only the newest request counts; the layer may be gone by now.
        if (mine !== request || removed || !vec) return;
        applied = key;
        vec.gl.setStyle(style);
      })
      .catch(() => {
        // The old look stays.
      });
  }

  if (o.vector && (o.webgl2 ?? supportsWebGL2)()) {
    startVector().catch(fallBack);
  } else {
    startRaster();
  }

  return {
    setLook,
    remove() {
      removed = true;
      stopVector();
      raster?.remove();
      raster = null;
    }
  };
}
