import { TILE_COLORS } from './tile-color';

/**
 * Layout of the Energieverteilung (a Sankey diagram): the sum on the left,
 * the rooms in the middle, the devices on the right; the width of a band is
 * the share of the sum. Pure functions: the widget only draws what they give.
 */

export interface FlowEntry {
  id: string;
  name: string;
  value: number;
  /** Area id; null/'' = no room. */
  roomId: string | null;
  roomName: string;
}

export interface FlowItem {
  id: string;
  name: string;
  value: number;
  /** The folded small devices of a room ("Sonstige"). */
  other?: boolean;
  /** How many devices are folded into an "other" item. */
  count?: number;
}

export interface FlowGroup {
  id: string;
  name: string;
  color: string;
  value: number;
  items: FlowItem[];
  /** The room is "Ohne Raum". */
  noRoom?: boolean;
  /** Not a room but the part of a main meter that no device accounts for ("Nicht gemessen"). */
  unmeasured?: boolean;
}

export const NO_ROOM_COLOR = 'var(--color-tile-slate)';
export const NO_ROOM_ID = '\u0000no-room';
export const UNMEASURED_ID = '\u0000unmeasured';

export interface GroupOptions {
  /** Items below this share of the sum are folded into "Sonstige" per room (default 2 %). */
  minShare?: number;
  otherLabel: string;
  noRoomLabel: string;
  unmeasuredLabel: string;
  /** The reading of a main meter (same unit as the values): the part beyond the devices is "Nicht gemessen". */
  mainTotal?: number | null;
}

/** One colour per room, stable: by the room's rank in the alphabet of all rooms shown. */
export function roomColors(rooms: { id: string; name: string }[]): Map<string, string> {
  const sorted = [...rooms].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
  return new Map(sorted.map((r, i) => [r.id, TILE_COLORS[i % TILE_COLORS.length]]));
}

/**
 * Rooms with their devices: devices without consumption are dropped, small
 * devices (< minShare of the sum) are folded into one "Sonstige" per room (a
 * single small device stays itself), rooms highest first with "Ohne Raum"
 * last. With a main meter the remainder is a group "Nicht gemessen" at the end.
 */
export function flowGroups(entries: FlowEntry[], o: GroupOptions): FlowGroup[] {
  const minShare = o.minShare ?? 0.02;
  const live = entries.filter((e) => e.value > 0 && Number.isFinite(e.value));
  const measured = live.reduce((a, e) => a + e.value, 0);
  const sum = Math.max(measured, o.mainTotal ?? 0);
  const rooms = new Map<string, { id: string; name: string; items: FlowItem[] }>();
  for (const e of live) {
    const id = e.roomId || NO_ROOM_ID;
    let g = rooms.get(id);
    if (!g) rooms.set(id, (g = { id, name: id === NO_ROOM_ID ? o.noRoomLabel : e.roomName, items: [] }));
    g.items.push({ id: e.id, name: e.name, value: e.value });
  }
  const colors = roomColors([...rooms.values()].filter((g) => g.id !== NO_ROOM_ID));
  const byItems = (a: FlowItem, b: FlowItem) => b.value - a.value || a.name.localeCompare(b.name) || a.id.localeCompare(b.id);
  const groups: FlowGroup[] = [...rooms.values()].map((g) => {
    const items = g.items.sort(byItems);
    const small = items.filter((i) => i.value / sum < minShare);
    let shown = items;
    if (small.length >= 2) {
      shown = [
        ...items.filter((i) => i.value / sum >= minShare),
        { id: `${g.id}:other`, name: o.otherLabel, value: small.reduce((a, i) => a + i.value, 0), other: true, count: small.length }
      ];
    }
    return {
      id: g.id,
      name: g.name,
      color: g.id === NO_ROOM_ID ? NO_ROOM_COLOR : (colors.get(g.id) ?? NO_ROOM_COLOR),
      value: items.reduce((a, i) => a + i.value, 0),
      items: shown.sort((a, b) => Number(a.other ?? false) - Number(b.other ?? false) || byItems(a, b)),
      noRoom: g.id === NO_ROOM_ID
    };
  });
  groups.sort((a, b) => Number(a.noRoom ?? false) - Number(b.noRoom ?? false) || b.value - a.value || a.name.localeCompare(b.name));
  const rest = (o.mainTotal ?? 0) - measured;
  if (o.mainTotal != null && rest > Math.max(1e-9, sum * 0.005)) {
    groups.push({
      id: UNMEASURED_ID,
      name: o.unmeasuredLabel,
      color: NO_ROOM_COLOR,
      value: rest,
      unmeasured: true,
      items: [{ id: UNMEASURED_ID, name: o.unmeasuredLabel, value: rest }]
    });
  }
  return groups;
}

export interface FlowNode {
  id: string;
  kind: 'source' | 'room' | 'item';
  groupId: string;
  x: number;
  y: number;
  w: number;
  h: number;
  /** Vertical room reserved for the label (>= the bar). */
  slotY: number;
  slotH: number;
  name: string;
  value: number;
  color: string;
  other?: boolean;
  count?: number;
}

export interface FlowLink {
  id: string;
  groupId: string;
  /** Closed ribbon. */
  d: string;
  /** Centre line, for the moving dashes. */
  mid: string;
  color: string;
  value: number;
}

export interface FlowLayout {
  width: number;
  height: number;
  total: number;
  nodes: FlowNode[];
  links: FlowLink[];
  /** x of the three columns (left edge of the bars) and the bar width. */
  cols: { source: number; room: number; item: number; bar: number };
}

export interface LayoutOptions {
  width: number;
  /** Fixed height; else chosen from the number of rows. */
  height?: number;
  /** Room left of the sum bar / right of the device bars for the labels. */
  padLeft?: number;
  padRight?: number;
  /** Least height of a row of labels. */
  minSlot?: number;
  sourceName: string;
}

const BAR = 12;
const GAP_ITEM = 4;
const GAP_ROOM = 24;
const PAD_Y = 6;
const TOP = 20;

const f = (n: number) => Math.round(n * 100) / 100;

/** The height that gives every device row its label: rows × slot plus the gaps between rooms. */
export function suggestHeight(groups: FlowGroup[], minSlot = 18): number {
  const rows = groups.reduce((a, g) => a + g.items.length, 0);
  return Math.min(640, Math.max(220, Math.ceil(rows * (minSlot + GAP_ITEM) + groups.length * GAP_ROOM + 2 * PAD_Y)));
}

function ribbon(x0: number, a0: number, a1: number, x1: number, b0: number, b1: number): { d: string; mid: string } {
  const xm = (x0 + x1) / 2;
  const d = `M${f(x0)} ${f(a0)}C${f(xm)} ${f(a0)},${f(xm)} ${f(b0)},${f(x1)} ${f(b0)}L${f(x1)} ${f(b1)}C${f(xm)} ${f(b1)},${f(xm)} ${f(a1)},${f(x0)} ${f(a1)}Z`;
  const am = (a0 + a1) / 2;
  const bm = (b0 + b1) / 2;
  return { d, mid: `M${f(x0)} ${f(am)}C${f(xm)} ${f(am)},${f(xm)} ${f(bm)},${f(x1)} ${f(bm)}` };
}

/**
 * Places the nodes and bands. One scale for all bands (height per unit); the
 * device rows get at least `minSlot` so their labels never touch, small bands
 * stay thin inside their row. A room stands at the middle of its devices, the
 * sum at the middle of everything.
 */
export function flowLayout(groups: FlowGroup[], o: LayoutOptions): FlowLayout {
  const minSlot = o.minSlot ?? 18;
  const padL = o.padLeft ?? 96;
  const padR = o.padRight ?? 170;
  const width = o.width;
  const total = groups.reduce((a, g) => a + g.value, 0);
  const height = o.height ?? suggestHeight(groups, minSlot);
  const avail = height - 2 * PAD_Y;
  const rows = groups.reduce((a, g) => a + g.items.length, 0);
  const gaps = groups.reduce((a, g) => a + (g.items.length - 1) * GAP_ITEM, 0) + Math.max(0, groups.length - 1) * GAP_ROOM;
  const need = (k: number) => groups.reduce((a, g) => a + g.items.reduce((b, i) => b + Math.max(k * i.value, minSlot), 0), 0) + gaps;
  let k = total > 0 ? Math.max(0, avail - gaps) / total : 0;
  if (rows > 0 && total > 0) {
    // Shrink the scale until the rows with their minimum slots fit.
    let lo = 0;
    let hi = k;
    if (need(hi) > avail) {
      for (let n = 0; n < 40; n++) {
        const mid = (lo + hi) / 2;
        if (need(mid) > avail) hi = mid;
        else lo = mid;
      }
      k = lo;
    }
  }
  const xs = { source: padL, item: Math.max(padL + 120, width - padR - BAR), bar: BAR, room: 0 };
  xs.room = Math.round((xs.source + xs.item) / 2 - BAR / 2);
  const nodes: FlowNode[] = [];
  const links: FlowLink[] = [];
  const spanH = need(k);
  const offsetY = TOP + PAD_Y + Math.max(0, (avail - spanH) / 2);
  const srcH = k * total;
  const srcY = offsetY + Math.max(0, (spanH - srcH) / 2);
  nodes.push({ id: 'source', kind: 'source', groupId: '', x: xs.source, y: srcY, w: BAR, h: srcH, slotY: srcY, slotH: srcH, name: o.sourceName, value: total, color: 'var(--color-text)' });
  let y = offsetY;
  let srcCursor = srcY;
  groups.forEach((g, gi) => {
    if (gi > 0) y += GAP_ROOM;
    const groupTop = y;
    const itemNodes: FlowNode[] = [];
    g.items.forEach((it, ii) => {
      if (ii > 0) y += GAP_ITEM;
      const h = k * it.value;
      const slotH = Math.max(h, minSlot);
      itemNodes.push({
        id: `i:${g.id}:${it.id}`,
        kind: 'item',
        groupId: g.id,
        x: xs.item,
        y: y + (slotH - h) / 2,
        w: BAR,
        h,
        slotY: y,
        slotH,
        name: it.name,
        value: it.value,
        color: g.color,
        other: it.other,
        count: it.count
      });
      y += slotH;
    });
    const groupH = y - groupTop;
    const gh = k * g.value;
    if (g.unmeasured) {
      const it = itemNodes[0];
      const r = ribbon(xs.source + BAR, srcCursor, srcCursor + gh, it.x, it.y, it.y + it.h);
      links.push({ id: `l:${g.id}`, groupId: g.id, ...r, color: g.color, value: g.value });
      srcCursor += gh;
      nodes.push(...itemNodes);
      return;
    }
    const roomY = groupTop + (groupH - gh) / 2;
    nodes.push({ id: `r:${g.id}`, kind: 'room', groupId: g.id, x: xs.room, y: roomY, w: BAR, h: gh, slotY: groupTop, slotH: groupH, name: g.name, value: g.value, color: g.color });
    const r = ribbon(xs.source + BAR, srcCursor, srcCursor + gh, xs.room, roomY, roomY + gh);
    links.push({ id: `s:${g.id}`, groupId: g.id, ...r, color: g.color, value: g.value });
    srcCursor += gh;
    let out = roomY;
    for (const it of itemNodes) {
      const rr = ribbon(xs.room + BAR, out, out + it.h, it.x, it.y, it.y + it.h);
      links.push({ id: `l:${it.id}`, groupId: g.id, ...rr, color: g.color, value: it.value });
      out += it.h;
    }
    nodes.push(...itemNodes);
  });
  return { width, height: Math.ceil(offsetY + spanH + PAD_Y), total, nodes, links, cols: xs };
}
