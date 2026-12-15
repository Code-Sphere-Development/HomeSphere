// @vitest-environment node
import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';
import { DEVICE_CATEGORIES } from './types';

// The categories that change the display must be exactly the core's categoryDisplay keys.
test('DEVICE_CATEGORIES contains exactly the keys of categoryDisplay in the core, plus the mobile ones', () => {
  const src = readFileSync(new URL('../../../../internal/devices/captypes.go', import.meta.url), 'utf8');
  const block = /var categoryDisplay = map\[string\]DisplayType\{([^}]*)\}/.exec(src)?.[1] ?? '';
  const keys = [...block.matchAll(/"(\w+)":/g)].map((m) => m[1]);
  expect(keys.length).toBeGreaterThan(0);
  expect(DEVICE_CATEGORIES.filter((c) => !['phone', 'watch', 'tablet'].includes(c))).toEqual(keys);
});
