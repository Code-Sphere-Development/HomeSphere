/**
 * The fixed colour palette of per-entry colours (widget option `colors`):
 * the tile colour tokens of the design system (tokens.css, white symbol
 * contrast >= 3:1). A stored colour is one of these names, nothing else.
 */
const VARS = {
  blue: 'var(--color-tile-blue)',
  green: 'var(--color-tile-green)',
  violet: 'var(--color-tile-violet)',
  cyan: 'var(--color-tile-cyan)',
  orange: 'var(--color-tile-orange)',
  pink: 'var(--color-tile-pink)',
  red: 'var(--color-tile-red)',
  indigo: 'var(--color-tile-indigo)',
  slate: 'var(--color-tile-slate)',
  teal: 'var(--color-tile-teal)',
  amber: 'var(--color-tile-amber)',
  yellow: 'var(--color-tile-yellow)',
} as const;

export type PaletteColor = keyof typeof VARS;

export const PALETTE = Object.keys(VARS) as PaletteColor[];

export const isPaletteColor = (v: unknown): v is PaletteColor => typeof v === 'string' && Object.hasOwn(VARS, v);

/** The CSS colour of a palette name (undefined for anything else, so no stored text ever reaches a style). */
export const paletteVar = (v: unknown): string | undefined => (isPaletteColor(v) ? VARS[v] : undefined);
