/**
 * Fit mode (kiosk, layout.fit): the tile grid fills the screen below
 * whatever stands above it (title, tab bar, subheader, page padding).
 */

/** What the page takes around the grid, in px. */
export type PageChrome = {
  /** Distance of the grid's top edge from the top of the document. */
  top: number;
  /** Space the page keeps below the grid (padding of its container). */
  bottom: number;
};

/**
 * Measures the real chrome around `el`: its document offset (everything
 * above it, whatever its height) and the bottom padding of its container.
 */
export function measureChrome(el: HTMLElement): PageChrome {
  const top = el.getBoundingClientRect().top + (typeof window === 'undefined' ? 0 : window.scrollY);
  const parent = el.parentElement;
  const bottom = parent ? parseFloat(getComputedStyle(parent).paddingBottom) || 0 : 0;
  return { top: Math.max(0, Math.round(top)), bottom: Math.max(0, Math.round(bottom)) };
}

/**
 * The CSS row height that lets `rows` tile rows in `sectionRows` rows of
 * sections fill the viewport below `chrome`: about 3rem per row of sections
 * (heading and spacing) and the gaps between tile rows are taken off, and a
 * row never gets lower than 2.5rem. Undefined without rows.
 */
export function fitRowHeight(rows: number, sectionRows: number, chrome: PageChrome): string | undefined {
  if (rows <= 0) return undefined;
  const offset = chrome.top + chrome.bottom;
  return `max(2.5rem, calc((100dvh - ${offset}px - ${sectionRows} * 3rem - ${Math.max(0, rows - sectionRows)} * var(--tile-gap)) / ${rows}))`;
}
