/** The map library, loaded when a map widget is on screen (not with the app). */
export type Leaflet = typeof import('leaflet');

let loading: Promise<Leaflet> | null = null;

/**
 * Leaflet and its style sheet as a chunk of their own: a dashboard without a
 * map never fetches them. Bundled with the app (no CDN, the Content-Security-
 * Policy allows the own origin only). Loaded once.
 */
export function loadLeaflet(): Promise<Leaflet> {
  loading ??= (async () => {
    await import('leaflet/dist/leaflet.css');
    const m = await import('leaflet');
    return ((m as { default?: Leaflet }).default ?? m) as Leaflet;
  })().catch((e) => {
    loading = null; // a failed load (offline) may be tried again
    throw e;
  });
  return loading;
}
