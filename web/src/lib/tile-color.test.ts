import { expect, test } from 'vitest';
import { TILE_COLORS, tileColor } from './tile-color';

test('the same key always gets the same tile colour from the palette', () => {
  expect(tileColor('hue')).toBe(tileColor('hue'));
  expect(TILE_COLORS).toContain(tileColor("matter"));
});

test('typical integration ids spread over several colours', () => {
  const ids = ['hue', 'matter', 'zigbee', 'tuya', 'dreame', 'fritzbox', 'pihole', 'speedtest', 'nina', 'wakeonlan', 'mobile_app', 'tasks'];
  expect(new Set(ids.map(tileColor)).size).toBeGreaterThanOrEqual(5);
});
