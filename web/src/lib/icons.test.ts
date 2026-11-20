import { expect, test } from 'vitest';
import { mdiHelpCircleOutline, mdiLightbulb, mdiLock, mdiThermometer } from '@mdi/js';
import { iconPath } from './icons';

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
