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
