import { describe, expect, it } from 'vitest';
import { capSizeRank, orderBySize } from './capOrder';

describe('orderBySize', () => {
  it('groups composite, input and compact cards and keeps the order within a group', () => {
    const caps = [
      { id: 'a', type: 'vacuum' },
      { id: 'b', type: 'button' },
      { id: 'c', type: 'select' },
      { id: 'd', type: 'switch' },
      { id: 'e', type: 'number' },
      { id: 'f', type: 'switch' },
      { id: 'g', type: 'text' }
    ];
    expect(orderBySize(caps).map((c) => c.id)).toEqual(['a', 'c', 'e', 'g', 'd', 'f', 'b']);
  });

  it('treats unknown types as cards with an input row', () => {
    expect(capSizeRank('something_new')).toBe(1);
  });

  it('does not change the input', () => {
    const caps = [{ type: 'switch' }, { type: 'vacuum' }];
    orderBySize(caps);
    expect(caps.map((c) => c.type)).toEqual(['switch', 'vacuum']);
  });
});
