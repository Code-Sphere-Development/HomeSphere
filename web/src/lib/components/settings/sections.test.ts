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
  expect(legacySettingsPath('#s-clients')).toBe('/settings/endgeraete');
  expect(legacySettingsPath('#s-profile')).toBe('/settings/profil');
  expect(legacySettingsPath('#s-nav')).toBe('/settings/navigation');
  expect(legacySettingsPath('#s-notify')).toBe('/settings/mitteilungen');
  for (const a of ['#s-password', '#s-pin', '#s-totp']) expect(legacySettingsPath(a)).toBe('/settings/sicherheit');
  expect(legacySettingsPath('')).toBeNull();
  expect(legacySettingsPath('#endgeraete')).toBeNull(); // never an anchor of the old page
  expect(legacySettingsPath('#hasOwnProperty')).toBeNull();
});
