/** The tile colours of the theme (tokens.css --color-tile-*), light and dark aware. */
export const TILE_COLORS = ['blue', 'green', 'violet', 'cyan', 'orange', 'pink', 'red', 'indigo', 'teal', 'amber'] as const;

/**
 * A stable colour for a key (e.g. a plugin id): the same key always gets the
 * same colour, different keys spread over the palette. Returns the CSS
 * variable, e.g. "var(--color-tile-violet)".
 */
export function tileColor(key: string): string {
  let h = 2166136261; // FNV-1a
  for (let i = 0; i < key.length; i++) {
    h ^= key.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return `var(--color-tile-${TILE_COLORS[(h >>> 0) % TILE_COLORS.length]})`;
}
