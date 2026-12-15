import { describe, expect, it } from 'vitest';
import { hiddenCount } from './fit-rows';

/** A layout model: rows of equal height, a "+N weitere" line once anything is hidden. */
function model(total: number, row: number, more: number, space: number) {
  return (hidden: number) => (total - hidden) * row + (hidden > 0 ? more : 0) > space;
}

describe('hiddenCount', () => {
  it('hides nothing when all rows fit, without reserving the "+N" line', () => {
    // 7 rows of 28 = 196 fit into 200; with the line (24) they would not.
    expect(hiddenCount(7, model(7, 28, 24, 200))).toBe(0);
  });

  it('shows 5 of 7 rows plus the line when 6 rows and the line do not fit', () => {
    // 5 rows + line = 164 fit into 170, 6 rows + line = 192 do not.
    expect(hiddenCount(7, model(7, 28, 24, 170))).toBe(2);
  });

  it('shows 6 of 7 rows when the line fits in place of the last one', () => {
    expect(hiddenCount(7, model(7, 28, 24, 195))).toBe(1);
  });

  it('is the minimum for every height: one row less hidden would be too tall', () => {
    const total = 12;
    for (let space = 80; space < 12 * 28; space += 1) {
      const over = model(total, 28, 24, space);
      const h = hiddenCount(total, over);
      expect(over(h) && h < total - 1).toBe(false);
      if (h > 0) expect(over(h - 1)).toBe(true);
    }
  });

  it('keeps one row even when nothing fits, and ignores lists of 0 or 1 rows', () => {
    expect(hiddenCount(5, () => true)).toBe(4);
    expect(hiddenCount(1, () => true)).toBe(0);
    expect(hiddenCount(0, () => true)).toBe(0);
  });

  it('needs only a logarithmic number of layouts', () => {
    let calls = 0;
    const over = model(64, 20, 20, 400);
    hiddenCount(64, (h) => (calls++, over(h)));
    expect(calls).toBeLessThanOrEqual(9);
  });
});
