import { writable } from 'svelte/store';
import { request } from './api';

/** The part of GET /admin/system/update the counter needs. */
export interface UpdateHint {
  agent: boolean;
  available: boolean;
  state: string;
}

/**
 * 1 while the host found new commits for HomeSphere (shown as a badge on the
 * Verwaltung entry and on the Aktualisierung page, never as a health warning),
 * else 0.
 */
export const systemUpdateAvailable = writable(0);

/** Whether an update is to be announced: new commits, an agent that checks, no update running. */
export const hasUpdate = (s: UpdateHint) => s.agent && s.available && s.state !== 'running';

export async function reloadSystemUpdate(): Promise<void> {
  try {
    systemUpdateAvailable.set(hasUpdate(await request<UpdateHint>('GET', '/admin/system/update')) ? 1 : 0);
  } catch {
    systemUpdateAvailable.set(0); // not an admin, no service or not reachable: no badge
  }
}
