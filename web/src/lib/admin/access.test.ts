import { beforeEach, expect, test } from 'vitest';
import { locale } from '$lib/i18n';
import type { AdminUser, Role } from '$lib/admin/types';
import { dashboardOpenToAll, effectiveRule } from './access';

const users = [{ id: 'u1', username: 'anna', display_name: 'Anna' }] as AdminUser[];
const roles = [{ id: 'r1', name: 'Familie', require_2fa: false }] as Role[];

beforeEach(() => locale.set('de'));

test('default dashboard: everyone, except denied subjects, or only the allowed ones', () => {
  expect(effectiveRule([], users, roles, true)).toBe('Sichtbar für alle angemeldeten Benutzer.');
  expect(effectiveRule([{ user_id: 'u1', allowed: false }, { role_id: 'r1', allowed: false }], users, roles, true)).toBe(
    'Sichtbar für alle angemeldeten Benutzer, außer Anna, Rolle Familie.'
  );
  expect(effectiveRule([{ user_id: 'u1', allowed: true }, { role_id: 'r1', allowed: false }], users, roles, true)).toBe('Nur für Anna (und Administratoren).');
});

test('other dashboards: administrators unless allowed', () => {
  expect(effectiveRule([], users, roles, false)).toBe('Nur für Administratoren.');
  expect(effectiveRule([{ role_id: 'r1', allowed: true }], users, roles, false)).toBe('Nur für Rolle Familie (und Administratoren).');
});

test('which templates are open to all', () => {
  expect(dashboardOpenToAll('media')).toBe(true);
  expect(dashboardOpenToAll('energy')).toBe(true);
  expect(dashboardOpenToAll('todo')).toBe(false);
  expect(dashboardOpenToAll(null)).toBe(false);
});
