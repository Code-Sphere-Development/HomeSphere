import { describe, expect, it } from 'vitest';
import { capKindRank, orderByKind } from './capOrder';

const ctrl = (c: { type: string }) => !['sensor', 'binary_sensor'].includes(c.type);

describe('orderByKind', () => {
  it('orders inputs, switches, buttons and plain values and keeps the order within a kind', () => {
    const caps = [
      { id: 'a', type: 'sensor' },
      { id: 'b', type: 'button' },
      { id: 'c', type: 'select' },
      { id: 'd', type: 'switch' },
      { id: 'e', type: 'number' },
      { id: 'f', type: 'lock' },
      { id: 'g', type: 'text' },
      { id: 'h', type: 'binary_sensor' }
    ];
    expect(orderByKind(caps, ctrl).map((c) => c.id)).toEqual(['c', 'e', 'g', 'd', 'f', 'b', 'a', 'h']);
  });

  it('ranks a capability without commands as a plain value, whatever its type', () => {
    expect(capKindRank('switch', false)).toBe(3);
    expect(capKindRank('button', false)).toBe(3);
  });

  it('treats unknown control types as inputs', () => {
    expect(capKindRank('something_new', true)).toBe(0);
  });

  it('does not change the input', () => {
    const caps = [{ type: 'switch' }, { type: 'select' }];
    orderByKind(caps, ctrl);
    expect(caps.map((c) => c.type)).toEqual(['switch', 'select']);
  });
});
