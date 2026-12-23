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

test('a plugin names the device type where no capability says it (3D printer)', async () => {
  const { autoDeviceType, declaredDeviceType } = await import('./types');
  const caps = [
    { type: 'light', display_type: 'light', attributes: null },
    { type: 'sensor', display_type: 'sensor', attributes: { device_type: 'printer' } }
  ];
  expect(declaredDeviceType(caps)).toBe('printer');
  expect(autoDeviceType(caps)).toBe('printer');
  // Unknown values and devices without the attribute keep the main capability.
  expect(autoDeviceType([{ type: 'light', display_type: 'light', attributes: { device_type: 'spaceship' } }])).toBe('light');
  expect(autoDeviceType([{ type: 'light', display_type: 'light' }])).toBe('light');
});
