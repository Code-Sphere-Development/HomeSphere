import { writable } from 'svelte/store';
import { request } from '../api';
import { setLocale } from '../i18n';
import { dropBrowserSubscription } from '../pushClient';

export interface User {
  id: string;
  username: string;
  display_name: string;
  email?: string;
  /** Additional e-mail addresses (sorted). */
  emails?: string[];
  kind: string;
  locale: string;
  is_admin: boolean;
  role_ids: string[];
}

/** GET /auth/state. */
export interface AuthState {
  setup_required: boolean;
  authenticated: boolean;
  user?: User;
  mfa_pending: boolean;
  totp_enrollment_required: boolean;
}

export interface SessionStore {
  /** false until the first /auth/state answered. */
  loaded: boolean;
  state: AuthState | null;
}

export const session = writable<SessionStore>({ loaded: false, state: null });

/** Reads the session state from the core and applies the user's language. */
export async function refresh(): Promise<AuthState> {
  const state = await request<AuthState>('GET', '/auth/state');
  if (state.user) setLocale(state.user.locale);
  session.set({ loaded: true, state });
  return state;
}

export async function logout(): Promise<void> {
  // The next person on this device must not receive this user's notifications.
  await dropBrowserSubscription();
  try {
    await request('POST', '/auth/logout');
  } finally {
    await refresh();
  }
}

const PUBLIC_PATHS = ['/login'];

/**
 * Where the app must send the user for the given state, or null if the
 * current path is right. A pending second factor and forced enrolment
 * confine the user to their page (the core refuses everything else).
 */
export function routeFor(state: AuthState, path: string): string | null {
  const is = (p: string) => path === p || path === p + '/';
  const inviting = path.startsWith('/invite/');
  const go = (target: string) => (is(target) ? null : target);

  if (state.setup_required) return go('/setup');
  if (!state.authenticated) return PUBLIC_PATHS.some(is) || inviting ? null : '/login';
  if (state.mfa_pending) return go('/mfa');
  if (state.totp_enrollment_required) return go('/enroll');
  if (is('/login') || is('/setup') || is('/mfa') || is('/enroll') || inviting) return '/';
  return null;
}
