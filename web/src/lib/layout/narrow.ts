import { minCells } from './minwidth';
import { columns, sectionCols, type SectionV2 } from './types';

/** The minimum width of a tile with a face (symbol, name, state), in rem. Grid.svelte and the choice below share it. */
export const MIN_TILE_REM = 9.5;

/** The tiles with a face (symbol, name, state): they must not get narrower than MIN_TILE_REM, whatever size the layout saved. */
export const TILE_TYPES: ReadonlySet<string> = new Set(['tile', 'light', 'lock', 'cover', 'group', 'climate', 'value']);

/**
 * The cell count a tile needs on the desktop grid (12 columns) of a content
 * area `gridPx` wide, when that is more than 2 (a 2-cell tile would be
 * narrower than the tile minimum, so widenNarrow would have to rebuild the
 * desktop layout); otherwise 0. Depends on the content width only, which the
 * grid does not influence (no feedback loop).
 */
export function desktopMinCells(gridPx: number, gapPx: number, remPx: number): number {
  if (!(gridPx > 0) || !(remPx > 0)) return 0;
  const cols = columns('desktop');
  const n = minCells(MIN_TILE_REM * remPx, (gridPx - gapPx * (cols - 1)) / cols, gapPx);
  return n > 2 ? n : 0;
}

/**
 * Whether widenNarrow would change a layout of `cols` columns at `cells`
 * minimum tile cells: a tile of the tile family narrower than that. Such a
 * desktop layout is replaced by the tablet layout of the dashboard in the view
 * (generated dashboards without tiles keep theirs: their lists and charts do
 * not need the minimum). All tabs count, so the choice does not hop with the tab.
 */
export function needsWidening(sections: readonly SectionV2[], cols: number, cells: number): boolean {
  if (cells <= 1) return false;
  return sections.some((s) => {
    const target = Math.min(cells, sectionCols(s, cols));
    return s.widgets.some((w) => TILE_TYPES.has(w.type) && w.w < target);
  });
}

export type ContentSize = { gridPx: number; gapPx: number; remPx: number };

/**
 * Observes the content area (main.content) of the shell and reports the width
 * the dashboard grid gets there (content box without padding), the tile gap
 * and the rem. Returns the cleanup.
 */
export function observeContentSize(on: (s: ContentSize) => void): () => void {
  const main = document.querySelector<HTMLElement>('main.content');
  if (!main) return () => {};
  const measure = () => {
    const cs = getComputedStyle(main);
    const probe = document.createElement('div');
    probe.style.cssText = 'position:absolute;visibility:hidden;width:var(--tile-gap);height:0';
    main.appendChild(probe);
    const gapPx = probe.offsetWidth;
    probe.remove();
    on({
      gridPx: main.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0),
      gapPx,
      remPx: parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
    });
  };
  measure();
  const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
  ro?.observe(main);
  window.addEventListener('resize', measure);
  return () => {
    ro?.disconnect();
    window.removeEventListener('resize', measure);
  };
}
