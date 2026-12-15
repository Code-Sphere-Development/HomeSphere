/** The bounds of a text capability: as internal/devices TextBounds (the core is authoritative). */
export interface TextBounds {
  min: number;
  max: number;
  /** The plugin's pattern, shown as a hint only: plugin-supplied regexes are never run here (ReDoS); the core checks it. */
  pattern: string | null;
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
  const p = attrs.pattern;
  const pattern = typeof p === 'string' && p !== '' && p.length <= TEXT_MAX_PATTERN ? p : null;
  return { min, max, pattern };
}

/** Why a text does not fit, or '' (length counts characters, as the core does). */
// The pattern is checked by the core only (it answers with a validation error).
export function textProblem(text: string, b: TextBounds): '' | 'short' | 'long' {
  const n = [...text].length;
  if (n < b.min) return 'short';
  if (n > b.max) return 'long';
  return '';
}

/** A name wrapped in Markdown marks (`*`, `_`, backticks) on both ends: "**ZX-2820**". */
const ENCLOSED = /^[*_`]+([^]*?)[*_`]+$/;

/**
 * The name of a device as shown: Markdown marks that enclose it and spaces
 * at either end are dropped ("**ZX-2820**" reads "ZX-2820"). Marks only
 * count when they sit on both ends; a lone trailing "_" or an "*" inside
 * stays. Display only: the stored name is never changed and edit fields
 * show the raw value. If nothing is left the raw name is shown.
 */
export function displayName(name: string | null | undefined): string {
  const raw = name ?? '';
  const trimmed = raw.trim();
  const inner = (ENCLOSED.exec(trimmed)?.[1] ?? trimmed).trim();
  return inner === '' ? raw : inner;
}
