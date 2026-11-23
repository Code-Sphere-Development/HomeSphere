import type { FormFactor } from '../formfactor';

/** Mirrors internal/dashboards (LayoutV2, SectionV2, WidgetV2). */
export interface WidgetV2 {
  id: string;
  type: string;
  /** x and y are optional: a widget without them is placed automatically. */
  x?: number;
  y?: number;
  w: number;
  h: number;
  capability_id?: string;
  device_id?: string;
  area_id?: string;
  config?: unknown;
  read_only?: boolean;
}

export interface SectionV2 {
  id: string;
  title: string;
  area_id: string;
  collapsible: boolean;
  /**
   * Width in dashboard columns; absent or 0: the full width. Sections flow
   * left to right in their order and wrap when a row is full; the widget
   * grid of a section is as wide as the section.
   */
  w?: number;
  widgets: WidgetV2[];
}

export interface LayoutV2 {
  version: number;
  fit: boolean;
  sections: SectionV2[];
}

/** Size limits of a widget type (shape of `sizes` in builtin-specs.json). `max` may be absent: unbounded. */
export interface SizeLimits {
  min: { w: number; h: number };
  max?: { w: number; h: number };
}

/** Limits shared with the Go side (internal/dashboards/layoutv2.go). */
export const MAX_WIDGETS = 500;
export const MAX_WIDGET_H = 64;
export const MAX_Y = MAX_WIDGETS * MAX_WIDGET_H;

/** The width of a section's widget grid on a dashboard of `cols` columns (SectionV2.Cols in Go). */
export function sectionCols(s: Pick<SectionV2, 'w'>, cols: number): number {
  const w = s.w ?? 0;
  return w <= 0 || w >= cols ? cols : Math.floor(w);
}

/**
 * The rows the sections form on a dashboard of `cols` columns: in order,
 * left to right, a new row when the next section does not fit beside the
 * ones before (the same flow CSS grid gives `span <width>` items).
 */
export function sectionRows<S extends Pick<SectionV2, 'w'>>(sections: S[], cols: number): S[][] {
  const rows: S[][] = [];
  let used = cols;
  for (const s of sections) {
    const w = sectionCols(s, cols);
    if (used + w > cols) {
      rows.push([]);
      used = 0;
    }
    rows[rows.length - 1].push(s);
    used += w;
  }
  return rows;
}

/** Grid width of a form factor: 4, 8 or 12. */
export function columns(ff: FormFactor): number {
  switch (ff) {
    case 'phone':
      return 4;
    case 'tablet':
      return 8;
    default:
      return 12;
  }
}
