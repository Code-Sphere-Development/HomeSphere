import { expect, test } from 'vitest';
import { isMobile } from './types';

test('mobile devices: phone, watch, tablet (any case), nothing else', () => {
  expect(['phone', ' Watch ', 'TABLET', 'smartphone'].map((category) => isMobile({ category }))).toEqual([true, true, true, true]);
  expect(['light', '', null].map((category) => isMobile({ category }))).toEqual([false, false, false]);
});
