/** Go duration strings as the core's settings take them ("72h", "1h30m", "90s"). */
const UNIT = '(?:ns|us|µs|ms|s|m|h)';
const DURATION_RE = new RegExp(`^(?:\\d+(?:\\.\\d+)?${UNIT})+$`);

export function isGoDuration(s: string): boolean {
  return DURATION_RE.test(s.trim());
}
