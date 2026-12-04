import type { HistoryPoint, HistoryRange } from './contract';
import { fetchHistory } from './host';

/**
 * A shared, short-lived cache over the history API for widgets that draw a
 * little chart per row (temperature list sparklines, trend arrows): one
 * request per capability and range per TTL however many widgets ask, and at
 * most MAX_ACTIVE requests in flight, so a long list does not open a storm
 * of connections. Failed requests are not cached.
 */
const TTL_MS = 10 * 60_000;
const MAX_ACTIVE = 3;

const cache = new Map<string, { at: number; points: Promise<HistoryPoint[]> }>();
let active = 0;
const waiting: (() => void)[] = [];

function slot(): Promise<void> {
  if (active < MAX_ACTIVE) {
    active++;
    return Promise.resolve();
  }
  return new Promise((resolve) => waiting.push(() => (active++, resolve())));
}
function release() {
  active--;
  waiting.shift()?.();
}

/** The history of capId over `range`: cached for ten minutes, requests limited in parallel. */
export function cachedHistory(capId: string, range: HistoryRange, now: number = Date.now()): Promise<HistoryPoint[]> {
  const key = `${capId}|${range}`;
  const hit = cache.get(key);
  if (hit && now - hit.at < TTL_MS) return hit.points;
  const points = slot().then(() => fetchHistory(capId, range).finally(release));
  cache.set(key, { at: now, points });
  points.catch(() => {
    if (cache.get(key)?.points === points) cache.delete(key);
  });
  return points;
}

/** Forgets everything (tests). */
export function clearHistoryCache(): void {
  cache.clear();
}
