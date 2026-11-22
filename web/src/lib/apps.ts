import { request } from './api';

export type AppStatus = 'up' | 'down' | 'unknown';

/** The user-side app view of GET /apps (internal/api apps handlers). */
export interface AppItem {
  id: string;
  slug: string;
  name: string;
  icon: string;
  open_mode: 'frame' | 'tab';
  status: AppStatus;
}

/** GET /apps: the apps the user may open, in display order (the core sorts them). */
export async function listApps(): Promise<AppItem[]> {
  const res = await request<{ apps: AppItem[] | null }>('GET', '/apps');
  return res.apps ?? [];
}

/** POST /apps/{id}/launch: a fresh single-use launch URL; never reuse it. */
export async function launchApp(id: string, next?: string): Promise<string> {
  const body = next === undefined ? {} : { next };
  const res = await request<{ url: string }>('POST', `/apps/${encodeURIComponent(id)}/launch`, body);
  return res.url;
}

/**
 * The same rule as the backend: a local absolute path only. Anything that
 * does not start with "/", starts with "//" or "/\", or contains a control
 * character (< 0x20, 0x7f) becomes "/".
 */
export function safeNext(s: string): string {
  if (!s.startsWith('/') || s.startsWith('//') || s.startsWith('/\\')) return '/';
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x20 || c === 0x7f) return '/';
  }
  return s;
}
