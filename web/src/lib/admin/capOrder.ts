// Order of the capability cards on the device page. The cards differ a lot in
// height (a vacuum or climate card with several controls, a select with its
// dropdown, a plain switch), and in a grid a short card next to a tall one
// looks oversized. So cards of a similar size are kept together: composite
// controls first, then the ones with an input row, then the compact ones.
// Within a group the device's own order stays (stable sort).

const LARGE = new Set(['vacuum', 'climate', 'light', 'media_player', 'cover', 'fan', 'water_heater', 'alarm', 'camera']);
const SMALL = new Set(['switch', 'lock', 'binary_sensor', 'sensor', 'event']);

/**
 * 0 = composite card, 1 = card with an input row (select, number, text …),
 * 2 = compact card with a toggle or value, 3 = button (kept together, so the
 * actions form their own block after the settings).
 */
export function capSizeRank(type: string): number {
  if (LARGE.has(type)) return 0;
  if (SMALL.has(type)) return 2;
  if (type === 'button') return 3;
  return 1;
}

/** The capabilities ordered by card size, keeping the given order within a size. */
export function orderBySize<T extends { type: string }>(caps: readonly T[]): T[] {
  return caps
    .map((c, i) => ({ c, i, r: capSizeRank(c.type) }))
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .map((x) => x.c);
}
