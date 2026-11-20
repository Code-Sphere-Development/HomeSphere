import { expect, test } from 'vitest';
import { detect } from './formfactor';

test('detect() thresholds: 599 phone, 600 tablet, 1023 tablet, 1024 desktop', () => {
  expect(detect(599)).toBe('phone');
  expect(detect(600)).toBe('tablet');
  expect(detect(1023)).toBe('tablet');
  expect(detect(1024)).toBe('desktop');
});

test('the device override wins over the width', () => {
  expect(detect(300, 'desktop')).toBe('desktop');
  expect(detect(2000, 'phone')).toBe('phone');
  expect(detect(300, 'auto')).toBe('phone');
  expect(detect(300, null)).toBe('phone');
});
