// Order of the capabilities inside a group on the device page. It is explicit
// and does not depend on the database or the plugin's luck: first by kind
// (inputs, switches, buttons, plain values), then in the device's own order.

/**
 * 0 = input (select, number, text and every other control), 1 = switch or
 * lock, 2 = button, 3 = plain value (no commands). Whether a capability is a
 * control is decided by the caller (isControl on the device page).
 */
export function capKindRank(type: string, control: boolean): number {
  if (!control) return 3;
  if (type === 'switch' || type === 'lock') return 1;
  if (type === 'button') return 2;
  return 0;
}

/** The capabilities ordered by kind, keeping the given order within a kind (stable). */
export function orderByKind<T extends { type: string }>(caps: readonly T[], isControl: (cap: T) => boolean): T[] {
  return caps
    .map((c, i) => ({ c, i, r: capKindRank(c.type, isControl(c)) }))
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .map((x) => x.c);
}
