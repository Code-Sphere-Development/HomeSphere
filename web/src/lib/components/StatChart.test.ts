// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { render } from '@testing-library/svelte';
import { AXIS_FONT, axisRoom } from './chartAxis';
import StatChart from './StatChart.svelte';
import type { StatPeriod } from '$lib/statistics';

const row = (day: number, increase: number): StatPeriod => ({
  start: `2026-12-${String(day).padStart(2, '0')}T00:00:00Z`,
  min: 0,
  max: increase,
  mean: increase,
  increase,
  covered_seconds: 86400,
  on_seconds: null,
  on_count: null
});

const kwh = (n: number, digits = 0) => `${new Intl.NumberFormat('de-DE', { maximumFractionDigits: digits }).format(n)} kWh`;

/** The width of a label set in a sans-serif face (Helvetica metrics in em), independent of the estimate in the component. */
const EM: Record<string, number> = { '.': 0.278, ',': 0.278, ' ': 0.278, k: 0.5, W: 0.944, h: 0.556 };
const needed = (s: string) => [...s].reduce((w, ch) => w + (EM[ch] ?? 0.556) * AXIS_FONT, 0);

for (const [name, peak, digits] of [
  ['short', 4, 0],
  ['four digits', 1234, 0],
  ['thousands with a decimal', 12345.6, 1],
  ['tiny', 0.05, 2]
] as const) {
  test(`the axis labels of "${name}" fit in the room left of the plot`, () => {
    const { container } = render(StatChart, { rows: [row(1, peak), row(2, peak / 2), row(3, peak)], kind: 'meter', label: (r: StatPeriod) => r.start.slice(8, 10), value: (v: number) => kwh(v, digits), axis: (v: number) => kwh(v, digits) });
    const texts = [...container.querySelectorAll<SVGTextElement>('text.axis')].filter((t) => t.getAttribute('text-anchor') === 'end' && /kWh/.test(t.textContent ?? ''));
    expect(texts.length).toBe(3);
    for (const t of texts) {
      // Right-aligned at x: the text starts at x − width, which must stay inside the chart (≥ 0).
      expect(Number(t.getAttribute('x')) - needed(t.textContent ?? '')).toBeGreaterThanOrEqual(0);
    }
  });
}

test('axisRoom grows with the widest label and never drops below the minimum', () => {
  expect(axisRoom(['4 kWh'], 60)).toBe(60);
  expect(axisRoom(['4'])).toBe(38);
  expect(axisRoom(['1.234 kWh', '0 kWh'])).toBeGreaterThan(axisRoom(['44 kWh']));
  expect(axisRoom(['12.345,6 kWh'])).toBeGreaterThan(axisRoom(['1.234 kWh']));
  expect(axisRoom([], 44)).toBe(44);
});
