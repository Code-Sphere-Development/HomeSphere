import { place } from './place';
import { flowSection, reflow, scaledSectionW } from './reflow';
import { MAX_WIDGET_H, sectionCols, type LayoutV2, type SectionV2, type SizeLimits, type WidgetV2 } from './types';

/**
 * Highest a tile may be on a derived (not saved) layout, per target grid
 * width: a list that is 12 rows high in a desktop column would otherwise
 * fill several phone screens. The tile keeps showing what it can (lists
 * scroll or fold the rest); a saved layout is never capped.
 */
export const MAX_DERIVED_H: Readonly<Record<number, number>> = { 4: 6, 8: 8 };

const finite = (n: number, fallback: number) => (Number.isFinite(n) ? n : fallback);

/**
 * The widgets of a placed section in the order a narrow screen shows them:
 * column by column, as on the wide grid. A column is a connected x range of
 * the layout (widgets whose x ranges overlap belong to one); columns are
 * read left to right, each from top to bottom (y, then x). A widget as wide
 * as the whole grid cuts the layout into parts above and below it that are
 * ordered on their own, so a header row stays a header row. Layouts without
 * clear columns end up in plain reading order (y, then x). Unpositioned
 * widgets come last in list order.
 */
export function columnOrder(widgets: WidgetV2[], cols: number): WidgetV2[] {
  return columnBlocks(widgets, cols).flatMap((b) => b.widgets);
}

/** A run of widgets read together: one desktop column, or a single full-width widget (`full`). */
export interface ColumnBlock {
  widgets: WidgetV2[];
  full: boolean;
}

/** The blocks columnOrder reads, in reading order; unpositioned widgets form one last block. */
export function columnBlocks(widgets: WidgetV2[], cols: number): ColumnBlock[] {
  const positioned = widgets.filter((w) => w.x !== undefined && w.y !== undefined);
  const rest = widgets.filter((w) => w.x === undefined || w.y === undefined);
  const byY = (a: WidgetV2, b: WidgetV2) => a.y! - b.y! || a.x! - b.x!;
  const wide = positioned.filter((w) => w.w >= cols).sort(byY);
  const out: ColumnBlock[] = [];
  let from = -Infinity;
  const part = (list: WidgetV2[]) => {
    const sorted = [...list].sort((a, b) => a.x! - b.x! || a.y! - b.y!);
    let band: WidgetV2[] = [];
    let end = -Infinity;
    const flush = () => {
      if (band.length > 0) out.push({ widgets: band.sort(byY), full: false });
    };
    for (const w of sorted) {
      if (band.length > 0 && w.x! >= end) {
        flush();
        band = [];
      }
      band.push(w);
      end = Math.max(end, w.x! + w.w);
    }
    flush();
  };
  for (const s of wide) {
    part(positioned.filter((w) => w.w < cols && w.y! >= from && w.y! < s.y!));
    out.push({ widgets: [s], full: true });
    from = s.y!;
  }
  part(positioned.filter((w) => w.w < cols && w.y! >= from));
  if (rest.length > 0) out.push({ widgets: rest, full: false });
  return out;
}

/** A tile that is a list or content area rather than a small tile: tall, or its type needs a bigger minimum. */
function isBig(w: WidgetV2, lim: SizeLimits | undefined): boolean {
  return w.h >= 3 || (lim?.min.h ?? 1) >= 3 || (lim?.min.w ?? 1) >= 3;
}

/**
 * Width and height of a widget on the narrow grid. Wide-grid widths are
 * judged in cells of a 12 column grid: a big one (see isBig) or one at
 * least 4 cells wide (a lock row, a thermostat, a pill) takes a column's
 * share: the full phone width, half the tablet. Smaller ones keep two cells
 * (two per phone row, four per tablet row). Never below the type's minimum.
 */
function derivedSize(w: WidgetV2, fromCols: number, toCols: number, sc: number, lim: SizeLimits | undefined): { w: number; h: number } {
  const wide = finite(w.w, 1) * 12 >= 4 * fromCols;
  const big = isBig(w, lim);
  let n: number;
  if (w.w <= 1) n = 1;
  else if (toCols <= 4) n = big || wide ? toCols : Math.ceil(toCols / 2);
  else {
    const scaled = Math.round((finite(w.w, 1) * toCols) / fromCols);
    n = big || wide ? Math.max(Math.ceil(toCols / 2), scaled) : Math.max(2, scaled);
  }
  if (lim) n = Math.max(n, Math.min(lim.min.w, sc));
  n = Math.min(Math.min(sc, lim?.max?.w || sc), Math.max(1, n));
  const cap = Math.max(MAX_DERIVED_H[toCols] ?? MAX_WIDGET_H, lim?.min.h ?? 1);
  const h = Math.min(MAX_WIDGET_H, cap, Math.max(1, finite(w.h, 1)));
  return { w: n, h };
}

const TABLET_COLS = 8;
const HALF = TABLET_COLS / 2;

const heightOf = (ws: WidgetV2[]) => ws.reduce((m, w) => Math.max(m, w.y! + w.h), 0);

/**
 * Tablet arrangement of a derived section: two equal columns of 4 cells.
 * Desktop column blocks go as a whole, one after the other, into the
 * currently shorter column (left on a tie); inside a block the order stays
 * and small tiles pair up. Full-width widgets stay full width and separate
 * the blocks above from those below. A block with a widget that cannot be
 * narrower than a column (minimum width) is laid out across the full width.
 */
function twoColumns(blocks: { widgets: WidgetV2[]; full: boolean }[]): WidgetV2[] {
  const out: WidgetV2[] = [];
  let y = 0;
  let group: WidgetV2[][] = [];
  const flushGroup = () => {
    const cols: { ws: WidgetV2[]; h: number }[] = [
      { ws: [], h: 0 },
      { ws: [], h: 0 }
    ];
    for (const ws of group) {
      const flowed = flowSection({ id: '', title: '', area_id: '', collapsible: false, widgets: ws }, HALF).widgets;
      const c = cols[0].h <= cols[1].h ? cols[0] : cols[1];
      c.ws.push(...flowed.map((w) => ({ ...w, y: w.y! + c.h })));
      c.h += heightOf(flowed);
    }
    cols.forEach((c, i) => out.push(...c.ws.map((w) => ({ ...w, x: w.x! + i * HALF, y: w.y! + y }))));
    y += Math.max(cols[0].h, cols[1].h);
    group = [];
  };
  for (const b of blocks) {
    if (b.full) {
      flushGroup();
      const full = flowSection({ id: '', title: '', area_id: '', collapsible: false, widgets: b.widgets }, TABLET_COLS).widgets;
      out.push(...full.map((w) => ({ ...w, y: w.y! + y })));
      y += heightOf(full);
    } else {
      group.push(b.widgets.map((w) => ({ ...w, w: Math.min(w.w, HALF) })));
    }
  }
  flushGroup();
  return out;
}

/**
 * The layout for a form factor that has none of its own, made from the one of
 * a wider grid. From a wider grid (desktop to phone/tablet) the tiles are
 * read column by column (columnOrder) and sized for the narrow grid
 * (derivedSize), then flowed in that order, so lists of one desktop column
 * stay together and nothing is squeezed into a quarter width. Any other
 * pair of grids is a plain reflow. Display/editor start only; the saved
 * layout is not touched.
 */
export function derive(
  l: LayoutV2, fromCols: number, toCols: number, limits?: (type: string) => SizeLimits | undefined
): LayoutV2 {
  if (fromCols <= toCols) return reflow(l, fromCols, toCols, limits);
  // Sizes that are not finite numbers (a broken saved layout) count as 1, as in reflow.
  const sane: LayoutV2 = {
    ...l,
    sections: l.sections.map((s) => ({ ...s, widgets: s.widgets.map((w) => ({ ...w, w: finite(w.w, 1), h: finite(w.h, 1) })) }))
  };
  const placed = place(sane, fromCols);
  const sections = placed.sections.map((s): SectionV2 => {
    const fromSC = sectionCols(s, fromCols);
    const w = scaledSectionW(s, fromCols, toCols);
    const out: SectionV2 = { ...s };
    if (w > 0) out.w = w;
    else delete out.w;
    const toSC = sectionCols(out, toCols);
    const sized = (wd: WidgetV2): WidgetV2 => {
      const c: WidgetV2 = { ...wd, ...derivedSize(wd, fromCols, toCols, toSC, limits?.(wd.type)) };
      delete c.x;
      delete c.y;
      return c;
    };
    if (toSC === TABLET_COLS) {
      return { ...out, widgets: twoColumns(columnBlocks(s.widgets, fromSC).map((b) => ({
          full: b.full || b.widgets.some((wd) => (limits?.(wd.type)?.min.w ?? 1) > TABLET_COLS / 2),
          widgets: b.widgets.map(sized)
        }))) };
    }
    return flowSection({ ...out, widgets: columnOrder(s.widgets, fromSC).map(sized) }, toSC);
  });
  return { ...placed, sections };
}
