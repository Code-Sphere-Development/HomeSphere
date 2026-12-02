/** The bounds of a text capability: as internal/devices TextBounds (the core is authoritative). */
export interface TextBounds {
  min: number;
  max: number;
  pattern: RegExp | null;
}

export const TEXT_DEFAULT_MAX = 255;
export const TEXT_HARD_MAX = 1000;
export const TEXT_MAX_PATTERN = 200;

/** Reads min_length, max_length and pattern; nonsense falls back to the defaults (0, 255), the maximum never exceeds 1000. */
export function textBounds(attrs: Record<string, unknown>): TextBounds {
  let min = 0;
  let max = TEXT_DEFAULT_MAX;
  const lo = attrs.min_length;
  const hi = attrs.max_length;
  if (typeof lo === 'number' && Number.isFinite(lo) && lo >= 0 && lo <= TEXT_HARD_MAX) min = Math.floor(lo);
  if (typeof hi === 'number' && Number.isFinite(hi) && hi >= 1) max = Math.min(Math.floor(hi), TEXT_HARD_MAX);
  if (max < min) {
    min = 0;
    max = TEXT_DEFAULT_MAX;
  }
  let pattern: RegExp | null = null;
  const p = attrs.pattern;
  if (typeof p === 'string' && p !== '' && p.length <= TEXT_MAX_PATTERN) {
    try {
      // Anchored like the core; only a hint here (JS and Go syntax differ slightly): the core decides.
      pattern = new RegExp(`^(?:${p})$`, 'u');
    } catch {
      pattern = null;
    }
  }
  return { min, max, pattern };
}

/** Why a text does not fit, or '' (length counts characters, as the core does). */
export function textProblem(text: string, b: TextBounds): '' | 'short' | 'long' | 'pattern' {
  const n = [...text].length;
  if (n < b.min) return 'short';
  if (n > b.max) return 'long';
  if (b.pattern && !b.pattern.test(text)) return 'pattern';
  return '';
}
