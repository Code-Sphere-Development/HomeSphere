import { place } from './place';
import type { LayoutV2, WidgetV2 } from './types';

/** Whether two placed widgets share a cell. */
export function intersects(a: WidgetV2, b: WidgetV2): boolean {
  return (
    a.x! < b.x! + b.w && b.x! < a.x! + a.w &&
    a.y! < b.y! + b.h && b.y! < a.y! + a.h
  );
}

/**
 * Pairs of widget ids that overlap within a section (after auto-placement
 * for a grid of `cols` columns). Widgets that cannot be placed are ignored.
 */
export function findOverlaps(l: LayoutV2, cols: number): Array<[string, string]> {
  const out: Array<[string, string]> = [];
  for (const s of place(l, cols).sections) {
    const ws = s.widgets.filter((w) => w.x !== undefined && w.y !== undefined);
    for (let i = 0; i < ws.length; i++) {
      for (let j = i + 1; j < ws.length; j++) {
        if (intersects(ws[i], ws[j])) out.push([ws[i].id, ws[j].id]);
      }
    }
  }
  return out;
}
