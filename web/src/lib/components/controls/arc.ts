/**
 * Geometry of the arc slider: a 270° arc from bottom left over the top to bottom
 * right with the gap at the bottom. Angles are in degrees, 0° = right (3 o'clock),
 * growing clockwise (SVG's y axis points down).
 */
export const ARC_START = 135;
export const ARC_END = 405;

/** Point on the circle with centre (cx, cy), radius r at the angle deg. */
export function polar(cx: number, cy: number, r: number, deg: number): [number, number] {
  const a = (deg * Math.PI) / 180;
  return [cx + r * Math.cos(a), cy + r * Math.sin(a)];
}

/** SVG path of the arc from angle a to angle b (clockwise). */
export function arcPath(cx: number, cy: number, r: number, a: number, b: number): string {
  const [x0, y0] = polar(cx, cy, r, a);
  const [x1, y1] = polar(cx, cy, r, b);
  return `M${x0.toFixed(3)} ${y0.toFixed(3)} A${r} ${r} 0 ${b - a > 180 ? 1 : 0} 1 ${x1.toFixed(3)} ${y1.toFixed(3)}`;
}

/** Share (0..1) of the value between min and max. */
export function fraction(v: number, min: number, max: number): number {
  if (!(max > min)) return 0;
  return Math.min(1, Math.max(0, (v - min) / (max - min)));
}

export function valueToAngle(v: number, min: number, max: number): number {
  return ARC_START + (ARC_END - ARC_START) * fraction(v, min, max);
}

/** Angle of a point relative to the centre, normalised to [90, 450) so the gap (bottom) is the cut. */
export function pointAngle(dx: number, dy: number): number {
  let a = (Math.atan2(dy, dx) * 180) / Math.PI;
  if (a < 90) a += 360;
  return a;
}

/**
 * Angle clamped onto the arc. In the gap the nearer end wins (left of the
 * bottom: start, right of it: end), so the value never wraps from max to min.
 */
export function clampAngle(a: number): number {
  return Math.min(ARC_END, Math.max(ARC_START, a));
}

export function angleToValue(a: number, min: number, max: number): number {
  return min + ((clampAngle(a) - ARC_START) / (ARC_END - ARC_START)) * (max - min);
}

/** Snaps to the grid of the step (multiples of step, as the device expects) and clamps to min..max. */
export function snap(v: number, min: number, max: number, step: number): number {
  const s = step > 0 ? step : 1;
  const r = Number((Math.round(v / s) * s).toFixed(6));
  return Math.min(max, Math.max(min, r));
}

/** The value for a point (offset from the centre of the dial). */
export function pointToValue(dx: number, dy: number, min: number, max: number, step: number): number {
  return snap(angleToValue(pointAngle(dx, dy), min, max), min, max, step);
}
