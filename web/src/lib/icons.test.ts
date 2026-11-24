import { expect, test } from 'vitest';
import { mdiHelpCircleOutline, mdiHome, mdiLightbulb, mdiLock, mdiThermometer } from '@mdi/js';
import { ICON_NAMES, iconPath, normalizeIcon } from './icons';

test('icon mapping: mdi:lightbulb resolves, unknown falls back to display-type default', () => {
  expect(iconPath('mdi:lightbulb')).toBe(mdiLightbulb);
  expect(iconPath('mdi:lightbulb', 'lock')).toBe(mdiLightbulb); // an own icon wins
  expect(iconPath('mdi:does-not-exist', 'lock')).toBe(mdiLock);
  expect(iconPath('', 'temperature')).toBe(mdiThermometer);
  expect(iconPath(null, 'lock')).toBe(mdiLock);
  expect(iconPath('lightbulb', 'lock')).toBe(mdiLock); // only the mdi: prefix is understood
  expect(iconPath('mdi:nope', 'no-such-display-type')).toBe(mdiHelpCircleOutline);
  expect(iconPath(undefined)).toBe(mdiHelpCircleOutline);
});

test('normalizeIcon: known names with or without mdi:, empty stays, unknown is null', () => {
  expect(normalizeIcon('home')).toBe('mdi:home');
  expect(normalizeIcon('  MDI:Home ')).toBe('mdi:home');
  expect(normalizeIcon('mdi:sofa')).toBe('mdi:sofa');
  expect(normalizeIcon('')).toBe('');
  expect(normalizeIcon('   ')).toBe('');
  expect(normalizeIcon('haus')).toBeNull();
  expect(normalizeIcon('mdi:does-not-exist')).toBeNull();
  expect(normalizeIcon('toString')).toBeNull(); // no prototype keys
  expect(iconPath(normalizeIcon('home'))).toBe(mdiHome);
  expect(ICON_NAMES).toContain('home');
  expect([...ICON_NAMES]).toEqual([...ICON_NAMES].sort());
});
