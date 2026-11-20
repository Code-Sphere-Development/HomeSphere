import { expect, test } from 'vitest';
import { routeFor, type AuthState } from './session';

const base: AuthState = {
  setup_required: false,
  authenticated: false,
  mfa_pending: false,
  totp_enrollment_required: false
};
const user = { id: 'u', username: 'a', display_name: 'A', kind: 'human', locale: 'de', is_admin: false, role_ids: [] };

test('setup comes first', () => {
  expect(routeFor({ ...base, setup_required: true }, '/login')).toBe('/setup');
  expect(routeFor({ ...base, setup_required: true }, '/setup')).toBeNull();
});

test('anonymous users may only see login and invitations', () => {
  expect(routeFor(base, '/')).toBe('/login');
  expect(routeFor(base, '/mfa')).toBe('/login');
  expect(routeFor(base, '/setup')).toBe('/login');
  expect(routeFor(base, '/login')).toBeNull();
  expect(routeFor(base, '/invite/abc')).toBeNull();
});

test('a pending second factor is confined to /mfa', () => {
  const s = { ...base, authenticated: true, user, mfa_pending: true };
  expect(routeFor(s, '/')).toBe('/mfa');
  expect(routeFor(s, '/login')).toBe('/mfa');
  expect(routeFor(s, '/mfa')).toBeNull();
});

test('forced enrolment is confined to /enroll', () => {
  const s = { ...base, authenticated: true, user, totp_enrollment_required: true };
  expect(routeFor(s, '/')).toBe('/enroll');
  expect(routeFor(s, '/enroll')).toBeNull();
});

test('a signed-in user is sent away from the sign-in pages', () => {
  const s = { ...base, authenticated: true, user };
  for (const p of ['/login', '/setup', '/mfa', '/enroll', '/invite/x']) expect(routeFor(s, p)).toBe('/');
  expect(routeFor(s, '/')).toBeNull();
});
