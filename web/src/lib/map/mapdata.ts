import { currentState, num, str, type Capability, type Device } from '$lib/devices';
import { displayName } from '$lib/text';
import { tileColor } from '$lib/tile-color';
import { initials, presenceEntries, presenceRows, type Live } from '$lib/widgets/home-data';

/**
 * Data preparation of the map widget: pure functions over the viewer's own
 * device list and the live states. Positions come only from location
 * capabilities the viewer may see (the core filters the list), the zone of a
 * position is the one the core worked out (the zone capability of the same
 * device), nothing is calculated here.
 */

/** A zone (Bereich with a location) as GET /map/config lists it, the primary one first. */
export interface MapZone {
  id: string;
  name: string;
  icon: string;
  latitude: number;
  longitude: number;
  radius_m: number;
  is_home: boolean;
  /** The primary Bereich: the home of the system. */
  is_primary: boolean;
}

/** GET /map/config. */
export interface MapConfig {
  enabled: boolean;
  /** The vector map is on (the image tiles are then its fallback). */
  vector?: boolean;
  /** Address template of the core's image tile proxy. */
  tiles: string;
  attribution: string;
  max_zoom: number;
  zones: MapZone[];
}

/** A position as the device reported it; `at` is when it was measured (ms). */
export interface Fix {
  lat: number;
  lon: number;
  accuracy: number | null;
  at: number;
}

/** A person or a device without a person, with its newest position if it has one. */
export interface MapEntry {
  /** Stable across updates: "p:<presence capability>" or "d:<device>". */
  key: string;
  kind: 'person' | 'device';
  name: string;
  initials: string;
  /** A colour of the theme, the same for the same entry every time. */
  color: string;
  fix: Fix | null;
  /** The newest position is older than STALE_MS. */
  stale: boolean;
  /** The name of the phone (or device) the position comes from; "" without one. */
  deviceName: string;
  /** The zone the core says it is in ("home" = the primary zone, a zone id, "away") and its label. */
  zoneId: string | null;
  zoneLabel: string;
  /** When the zone capability last reported (ISO), for "seit …". */
  since: string | null;
}

/** A position older than this is shown dimmed and as "zuletzt …" (24 hours). */
export const STALE_MS = 24 * 3600 * 1000;

/** The keys of the capabilities a located device brings (internal/mobile/caps.go). */
const KEY_LOCATION = 'location';
const KEY_ZONE = 'zone';

const validLat = (v: number) => v >= -90 && v <= 90;
const validLon = (v: number) => v >= -180 && v <= 180;

/** The position a location capability reports, or null (never reported, no coordinates, unavailable). */
export function readFix(cap: Capability, live: Live): Fix | null {
  const s = currentState(cap, live(cap.id));
  if (s.availability === 'unavailable') return null;
  const lat = num(s.reported, 'latitude');
  const lon = num(s.reported, 'longitude');
  if (lat === undefined || lon === undefined || !validLat(lat) || !validLon(lon)) return null;
  const acc = num(s.reported, 'accuracy_m');
  const ts = str(s.reported, 'timestamp') ?? s.reported_at ?? '';
  const at = Date.parse(ts);
  return { lat, lon, accuracy: acc !== undefined && acc >= 0 ? acc : null, at: Number.isNaN(at) ? 0 : at };
}

interface Located {
  device: Device;
  fix: Fix | null;
  zoneId: string | null;
  zoneLabel: string;
  since: string | null;
  presenceId: string | null;
}

function located(devices: Device[], live: Live): Located[] {
  const out: Located[] = [];
  for (const device of devices) {
    if (device.is_group) continue;
    const loc = device.capabilities.find((c) => c.key === KEY_LOCATION && c.level !== 'none');
    if (!loc) continue;
    const zone = device.capabilities.find((c) => c.key === KEY_ZONE && c.level !== 'none');
    let zoneId: string | null = null;
    let zoneLabel = '';
    let since: string | null = null;
    if (zone) {
      const zs = currentState(zone, live(zone.id));
      const v = str(zs.reported, 'value');
      if (v) {
        zoneId = v;
        const labels = zone.attributes?.value_labels;
        const label = labels && typeof labels === 'object' ? (labels as Record<string, unknown>)[v] : undefined;
        zoneLabel = typeof label === 'string' && label ? label : v;
        since = zs.reported_at;
      }
    }
    const presence = device.capabilities.find((c) => c.display_type === 'presence' && c.level !== 'none');
    out.push({ device, fix: readFix(loc, live), zoneId, zoneLabel, since, presenceId: presence?.id ?? null });
  }
  return out;
}

const newest = (a: Located, b: Located) => (b.fix?.at ?? -1) - (a.fix?.at ?? -1);

/**
 * People (the presence helpers) with the newest position among the phones
 * the viewer sees, then devices with a position that belong to nobody. The
 * people are sorted by name, so are the devices. Entries without any
 * position stay in the list (people only; a device without position is
 * nothing to show).
 */
export function mapEntries(devices: Device[], live: Live, nowMs: number): MapEntry[] {
  const locs = located(devices, live);
  const byPresence = new Map<string, Located>();
  for (const l of locs) if (l.presenceId) byPresence.set(l.presenceId, l);
  const owned = new Set<string>();
  const people: MapEntry[] = [];
  const rows = presenceRows(devices, live, { devices: false });
  for (const p of presenceEntries(rows).filter((e) => e.person)) {
    const mine = p.sources.map((id) => byPresence.get(id)).filter((l): l is Located => !!l);
    for (const l of mine) owned.add(l.device.id);
    const best = [...mine].sort(newest)[0];
    people.push(entry(`p:${p.capabilityId}`, 'person', p.name, best, nowMs));
  }
  const extra = locs
    .filter((l) => !owned.has(l.device.id) && l.fix)
    .map((l) => entry(`d:${l.device.id}`, 'device', displayName(l.device.name), l, nowMs));
  const byName = (a: MapEntry, b: MapEntry) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true }) || a.key.localeCompare(b.key);
  return [...people.sort(byName), ...extra.sort(byName)];
}

function entry(key: string, kind: 'person' | 'device', name: string, l: Located | undefined, nowMs: number): MapEntry {
  const fix = l?.fix ?? null;
  return {
    key,
    kind,
    name,
    initials: initials(name),
    color: tileColor(key),
    fix,
    stale: fix !== null && nowMs - fix.at > STALE_MS,
    deviceName: l ? displayName(l.device.name) : '',
    zoneId: l?.zoneId ?? null,
    zoneLabel: l?.zoneLabel ?? '',
    since: l?.since ?? null
  };
}

/** The colour of a zone: the accent for the primary zone, otherwise stable per id. */
export const zoneColor = (z: Pick<MapZone, 'id' | 'is_primary'>): string => (z.is_primary ? 'var(--color-accent)' : tileColor(`z:${z.id}`));

/**
 * Entries (with a fresh or stale position) the core says are in the zone. The
 * zone capability reports its own id for a zone and "home" for the primary one.
 */
export function inZone(entries: MapEntry[], zone: Pick<MapZone, 'id' | 'is_primary'>): MapEntry[] {
  return entries.filter((e) => e.kind === 'person' && e.fix !== null && !e.stale && (e.zoneId === zone.id || (zone.is_primary && e.zoneId === 'home')));
}

/** How old a report is, rounded: ["now"], ["min", 2], ["hour", 3], ["day", 1]. */
export function ageParts(ms: number): ['now'] | ['min' | 'hour' | 'day', number] {
  const min = Math.floor(Math.max(0, ms) / 60000);
  if (min < 1) return ['now'];
  if (min < 60) return ['min', min];
  const hours = Math.floor(min / 60);
  if (hours < 48) return ['hour', hours];
  return ['day', Math.floor(hours / 24)];
}

/** Whether two fixes are the same report (a marker moves only for a new one). */
export const sameFix = (a: Fix | null, b: Fix | null): boolean =>
  a === b || (a !== null && b !== null && a.lat === b.lat && a.lon === b.lon && a.at === b.at && a.accuracy === b.accuracy);

/** Bounds [[south, west], [north, east]] of points and zone circles; null for nothing. */
export function boundsOf(points: { lat: number; lon: number; radiusM?: number }[]): [[number, number], [number, number]] | null {
  if (points.length === 0) return null;
  let s = 90;
  let n = -90;
  let w = 180;
  let e = -180;
  for (const p of points) {
    // A radius in metres as degrees (good enough for fitting a view).
    const dLat = (p.radiusM ?? 0) / 111320;
    const dLon = dLat / Math.max(0.01, Math.cos((p.lat * Math.PI) / 180));
    s = Math.min(s, p.lat - dLat);
    n = Math.max(n, p.lat + dLat);
    w = Math.min(w, p.lon - dLon);
    e = Math.max(e, p.lon + dLon);
  }
  return [
    [Math.max(-85, s), Math.max(-180, w)],
    [Math.min(85, n), Math.min(180, e)]
  ];
}
