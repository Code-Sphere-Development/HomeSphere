import { expect, test } from 'vitest';
import { legacySettingsPath, settingsGroups } from './sections';

test('one page per section, in a fixed order; old fragment links lead to their page', () => {
  expect(settingsGroups()[0].items.map((i) => i.href)).toEqual([
    '/settings/profil',
    '/settings/navigation',
    '/settings/mitteilungen',
    '/settings/endgeraete',
    '/settings/sicherheit'
  ]);
  expect(legacySettingsPath('#endgeraete')).toBe('/settings/endgeraete');
  expect(legacySettingsPath('')).toBeNull();
  expect(legacySettingsPath('#unknown')).toBeNull();
});
