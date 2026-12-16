import { field } from './devices';

/** internal/dashboards VisibleIf: show a widget only while a capability's value compares true. */
export interface VisibleIf {
  capability_id: string;
  op: 'eq' | 'ne' | 'gt' | 'lt';
  value: string | number | boolean;
}

export const VISIBLE_OPS = ['eq', 'ne', 'gt', 'lt'] as const;

/**
 * The comparable value of a capability state: `value` of a sensor, else
 * `option` of a select (also the helper timer: idle/active/paused),
 * `on` as "on"/"off" (switches, binary sensors), `locked` as
 * "locked"/"unlocked", else `state` or `mode`. undefined: nothing to compare.
 */
export function stateValue(reported: unknown): string | number | boolean | undefined {
  if (reported !== null && typeof reported !== 'object') return reported as string | number | boolean | undefined;
  const v = field(reported, 'value');
  if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') return v;
  const on = field(reported, 'on');
  if (typeof on === 'boolean') return on ? 'on' : 'off';
  const locked = field(reported, 'locked');
  if (typeof locked === 'boolean') return locked ? 'locked' : 'unlocked';
  for (const k of ['option', 'state', 'mode']) {
    const s = field(reported, k);
    if (typeof s === 'string') return s;
  }
  return undefined;
}

const asNumber = (v: unknown): number | undefined => {
  if (typeof v === 'number') return Number.isFinite(v) ? v : undefined;
  if (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v.replace(',', '.')))) return Number(v.replace(',', '.'));
  return undefined;
};

/** Booleans compare as "on"/"off", text without case. */
const norm = (v: string | number | boolean): string => (typeof v === 'boolean' ? (v ? 'on' : 'off') : String(v).trim().toLowerCase());

/**
 * Whether the condition holds for the capability's state. A capability
 * without a state (not visible to the viewer, nothing reported yet) or an
 * unavailable one is not satisfied: the widget stays hidden, for `ne` too.
 */
export function isVisible(cond: VisibleIf | undefined, state: { availability: string; reported: unknown } | undefined): boolean {
  if (!cond) return true;
  if (!state || state.availability === 'unavailable') return false;
  const cur = stateValue(state.reported);
  if (cur === undefined) return false;
  switch (cond.op) {
    case 'gt':
    case 'lt': {
      const a = asNumber(cur);
      const b = asNumber(cond.value);
      if (a === undefined || b === undefined) return false;
      return cond.op === 'gt' ? a > b : a < b;
    }
    case 'eq':
    case 'ne': {
      const a = asNumber(cur);
      const b = asNumber(cond.value);
      const same = a !== undefined && b !== undefined && typeof cur !== 'boolean' && typeof cond.value !== 'boolean' ? a === b : norm(cur) === norm(cond.value);
      return cond.op === 'eq' ? same : !same;
    }
  }
  return false;
}

/** A value typed in the editor: true/false, a number, else text. */
export function parseValue(text: string): string | number | boolean {
  const s = text.trim();
  if (s === 'true') return true;
  if (s === 'false') return false;
  const n = Number(s.replace(',', '.'));
  return s !== '' && Number.isFinite(n) ? n : s;
}

/** The condition of a stored widget, if it has a well-formed one. */
export function visibleIfOf(w: { visible_if?: unknown }): VisibleIf | undefined {
  const v = w.visible_if;
  if (!v || typeof v !== 'object') return undefined;
  const c = v as Record<string, unknown>;
  if (typeof c.capability_id !== 'string' || !c.capability_id) return undefined;
  if (!(VISIBLE_OPS as readonly unknown[]).includes(c.op)) return undefined;
  if (!['string', 'number', 'boolean'].includes(typeof c.value)) return undefined;
  return { capability_id: c.capability_id, op: c.op as VisibleIf['op'], value: c.value as VisibleIf['value'] };
}
