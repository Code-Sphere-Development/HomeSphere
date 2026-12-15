/** Font size of the axis labels of StatChart (px, as in its style). */
export const AXIS_FONT = 11;
/** Gap between the labels and the plot. */
const GAP = 6;

/**
 * The room (in chart units = px) the value labels left of a plot need: the
 * widest label, measured by an estimate that errs on the wide side (digits
 * and letters about 0.62 em, capitals and "m" wider, the point, comma and space narrower),
 * plus the gap. At least `min`, so charts of short labels keep their look. A
 * fixed room cut off long labels ("1.234 kWh" became "34 kWh").
 */
export function axisRoom(labels: string[], min = 38): number {
  const em = (ch: string) => ('.,: '.includes(ch) ? 0.34 : ch === '-' || ch === '\u2212' ? 0.45 : /[A-Zmw%]/.test(ch) ? 0.95 : 0.62);
  const width = (s: string) => [...s].reduce((w, ch) => w + em(ch) * AXIS_FONT, 0);
  return Math.max(min, Math.ceil(Math.max(0, ...labels.map(width))) + GAP + 2);
}
