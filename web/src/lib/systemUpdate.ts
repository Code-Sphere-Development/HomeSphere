import { writable } from 'svelte/store';
import { request } from './api';

/** The part of GET /admin/system/update the counter needs. */
export interface UpdateHint {
  agent: boolean;
  available: boolean;
  state: string;
  /** The newest release (release channel); absent on the source channel. */
  latest_release?: { tag: string } | null;
}

/**
 * 1 while the host found new commits for HomeSphere (shown as a badge on the
 * Verwaltung entry and on the Aktualisierung page, never as a health warning),
 * else 0.
 */
export const systemUpdateAvailable = writable(0);

/** The version the core would update to ('' = unknown, e.g. new commits only); for the banner on the Verwaltung. */
export const systemUpdateVersion = writable('');

/** Whether an update is to be announced: new commits, an agent that checks, no update running. */
export const hasUpdate = (s: UpdateHint) => s.agent && s.available && s.state !== 'running';

export async function reloadSystemUpdate(): Promise<void> {
  try {
    const hint = await request<UpdateHint>('GET', '/admin/system/update');
    const available = hasUpdate(hint);
    systemUpdateAvailable.set(available ? 1 : 0);
    systemUpdateVersion.set(available ? (hint.latest_release?.tag ?? '') : '');
  } catch {
    systemUpdateAvailable.set(0); // not an admin, no service or not reachable: no badge
    systemUpdateVersion.set('');
  }
}
