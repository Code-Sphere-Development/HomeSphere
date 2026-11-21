import type { HistoryPoint } from '../contract';

export interface Sample {
  t: number;
  v: number;
}

export interface Series {
  samples: Sample[];
  min: number;
  max: number;
  current: number;
}

/** The numeric value of a reported state: "value", else the first numeric field. */
export function numericOf(reported: unknown): number | undefined {
  if (typeof reported === 'number' && Number.isFinite(reported)) return reported;
  if (!reported || typeof reported !== 'object') return undefined;
  const o = reported as Record<string, unknown>;
  if (typeof o.value === 'number' && Number.isFinite(o.value)) return o.value;
  for (const v of Object.values(o)) if (typeof v === 'number' && Number.isFinite(v)) return v;
  return undefined;
}

/** The plottable samples (numeric values with a valid time), oldest first; null when there are none. */
export function toSeries(points: HistoryPoint[]): Series | null {
  const samples: Sample[] = [];
  for (const p of points) {
    const v = numericOf(p.reported);
    const t = Date.parse(p.ts);
    if (v !== undefined && Number.isFinite(t)) samples.push({ t, v });
  }
  if (samples.length === 0) return null;
  samples.sort((a, b) => a.t - b.t);
  const values = samples.map((s) => s.v);
  return { samples, min: Math.min(...values), max: Math.max(...values), current: samples[samples.length - 1].v };
}

/** SVG path of the series in a w × h box (flat series: a centred line; one sample: a dot-length segment). */
export function linePath(s: Series, w: number, h: number, pad = 4): string {
  const t0 = s.samples[0].t;
  const span = s.samples[s.samples.length - 1].t - t0;
  const range = s.max - s.min;
  const x = (t: number) => (span === 0 ? w / 2 : pad + ((t - t0) / span) * (w - 2 * pad));
  const y = (v: number) => (range === 0 ? h / 2 : h - pad - ((v - s.min) / range) * (h - 2 * pad));
  const pts = s.samples.map((p) => `${x(p.t).toFixed(1)} ${y(p.v).toFixed(1)}`);
  if (pts.length === 1) pts.push(`${(w / 2 + 1).toFixed(1)} ${y(s.samples[0].v).toFixed(1)}`);
  return 'M' + pts.join(' L');
}
