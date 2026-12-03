/**
 * The tile colours of the theme (tokens.css --color-tile-*, light and dark),
 * written out so the theme test sees every token used.
 */
export const TILE_COLORS = [
  'var(--color-tile-blue)',
  'var(--color-tile-green)',
  'var(--color-tile-violet)',
  'var(--color-tile-cyan)',
  'var(--color-tile-orange)',
  'var(--color-tile-pink)',
  'var(--color-tile-red)',
  'var(--color-tile-indigo)',
  'var(--color-tile-teal)',
  'var(--color-tile-amber)'
] as const;

/**
 * A stable colour for a key (e.g. a plugin id): the same key always gets the
 * same colour, different keys spread over the palette.
 */
export function tileColor(key: string): string {
  let h = 2166136261; // FNV-1a
  for (let i = 0; i < key.length; i++) {
    h ^= key.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return TILE_COLORS[(h >>> 0) % TILE_COLORS.length];
}
