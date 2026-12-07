import { request } from './api';

/** The administrator's view of the app push (APNs) setup: never the key itself (internal/api apns_handlers.go). */
export interface ApnsAdminState {
  configured: boolean;
  key_id: string;
  team_id: string;
  topic: string;
  invalid: boolean;
}

/** What the administrator enters; an empty key keeps the stored one. */
export interface ApnsInput {
  key: string;
  key_id: string;
  team_id: string;
  topic: string;
}

/** The bundle ID of the HomeSphere app, the default topic. */
export const DEFAULT_APNS_TOPIC = 'de.codesphere.homesphere';

export const getApnsAdmin = () => request<ApnsAdminState>('GET', '/admin/notify/app');
export const setApns = (input: ApnsInput) => request<ApnsAdminState>('PUT', '/admin/notify/app', input);
export const clearApns = () => request<void>('DELETE', '/admin/notify/app');

/** Whether key ID and team ID have the shape Apple uses (10 characters, A-Z and 0-9). */
export const validAppleId = (v: string) => /^[A-Z0-9]{10}$/.test(v.trim());
