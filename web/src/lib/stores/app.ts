import { writable } from 'svelte/store';
import { request } from '../api';
import { listApps, type AppItem } from '../apps';
import type { FormFactor, FormFactorOverride } from '../formfactor';
import { loadNavigation, type Navigation } from '../nav';
import { loadPluginUIs, type PluginUI } from '../plugins';
import type { Theme } from '../theme/theme';
import type { User } from './session';

/** clientView of internal/api/client_handlers.go. */
export interface Client {
  id: string;
  name: string;
  user_agent: string;
  form_factor_override: FormFactorOverride;
  /** The client's own colour scheme; null inherits the user's. */
  theme: Theme | null;
  /** Kiosk mode of this client (wall display). */
  kiosk: boolean;
  kiosk_idle_minutes: number;
  /** Dimming window in local time; null = none. */
  kiosk_dim: { from: string; to: string } | null;
  created_at: string;
  last_seen_at: string;
  revoked: boolean;
  current: boolean;
}

/** GET /me: the user and, for sessions, the current client. */
export interface Me extends User {
  client?: Client;
  /** The colour scheme in effect (client -> user -> auto). */
  theme: Theme;
  /** The user's own colour scheme; null = not set. */
  user_theme: Theme | null;
}

export interface AppData {
  me: Me | null;
  navigation: Navigation | null;
  plugins: PluginUI[];
  /** The apps the user may open, in display order. */
  apps: AppItem[];
}

/** The layout class in use (screen width, or the client's fixed setting). */
export const formFactor = writable<FormFactor>('desktop');

/** What the signed-in shell needs: user, client, navigation, plugin pages, apps. */
export const app = writable<AppData>({ me: null, navigation: null, plugins: [], apps: [] });

let current: AppData = { me: null, navigation: null, plugins: [], apps: [] };
app.subscribe((v) => (current = v));

/** The id of this Endgerät ("" without a client, e.g. not yet known). */
export function currentClientId(): string {
  return current.me?.client?.id ?? '';
}

export async function loadApp(): Promise<void> {
  const me = await request<Me>('GET', '/me');
  const [navigation, plugins, apps] = await Promise.all([
    loadNavigation(me.client?.id ?? ''),
    loadPluginUIs().catch(() => [] as PluginUI[]), // plugin pages are optional
    listApps().catch(() => [] as AppItem[]) // so are apps
  ]);
  app.set({ me, navigation, plugins, apps });
}

/** Reloads the navigation of this client (after settings or access changed). */
export async function reloadNavigation(): Promise<void> {
  const [navigation, apps] = await Promise.all([
    loadNavigation(currentClientId()),
    listApps().catch(() => current.apps) // keep the old list if only this fails
  ]);
  app.update((a) => ({ ...a, navigation, apps }));
}

export async function reloadPlugins(): Promise<void> {
  const plugins = await loadPluginUIs().catch(() => [] as PluginUI[]);
  app.update((a) => ({ ...a, plugins }));
}

export async function reloadMe(): Promise<void> {
  const me = await request<Me>('GET', '/me');
  app.update((a) => ({ ...a, me }));
}

export function clearApp(): void {
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
}
