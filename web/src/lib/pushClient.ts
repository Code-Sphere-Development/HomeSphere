import { ApiError, request } from './api';
import { keyToBytes } from './push';

/** A subscription as the core lists it (internal/api push_handlers.go). */
export interface PushSub {
  id: string;
  client_id: string;
  endpoint: string;
  created_at: string;
  last_ok_at: string | null;
  failures: number;
}

/** Oldest first, then id: the order of the core, kept explicit. */
export function sortSubs(list: PushSub[]): PushSub[] {
  return [...list].sort((a, b) => a.created_at.localeCompare(b.created_at) || a.id.localeCompare(b.id));
}

export async function listPushSubs(): Promise<PushSub[]> {
  const r = await request<{ subscriptions: PushSub[] }>('GET', '/me/push-subscriptions');
  return sortSubs(r.subscriptions);
}

/** Thrown when no service worker registration is there to subscribe with. */
export class NoWorkerError extends Error {}

async function registration(): Promise<ServiceWorkerRegistration> {
  const reg = await Promise.race([
    navigator.serviceWorker.ready,
    new Promise<undefined>((resolve) => setTimeout(() => resolve(undefined), 5000))
  ]);
  if (!reg) throw new NoWorkerError();
  return reg;
}

/** This browser's own push subscription, if any. */
export async function currentBrowserSubscription(): Promise<PushSubscription | null> {
  try {
    return await (await registration()).pushManager.getSubscription();
  } catch {
    return null;
  }
}

/** What GET /push/vapid-public-key says. */
export interface VapidInfo {
  public_key: string;
  /** An administrator set the VAPID contact (Apple's push service refuses the default). */
  contact_configured: boolean;
}

export const vapidInfo = () => request<VapidInfo>('GET', '/push/vapid-public-key');

/**
 * Asks for the permission (call from a click), subscribes this browser with
 * the core's VAPID key and registers the subscription for the signed-in
 * client. Returns false if the permission was not granted. If the core says
 * the endpoint belongs to somebody else (409: this browser was subscribed
 * for another user), the browser subscription is dropped and a new one
 * (new endpoint) is made, once.
 */
export async function subscribePush(): Promise<boolean> {
  if ((await Notification.requestPermission()) !== 'granted') return false;
  const reg = await registration();
  const { public_key } = await vapidInfo();
  const attempt = async () => {
    // A subscription made for another key (the core's key was replaced) is useless.
    const old = await reg.pushManager.getSubscription();
    if (old) await old.unsubscribe();
    const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyToBytes(public_key) });
    try {
      await request('POST', '/me/push-subscriptions', sub.toJSON());
    } catch (e) {
      await sub.unsubscribe(); // do not keep a browser subscription the core does not know
      throw e;
    }
  };
  try {
    await attempt();
  } catch (e) {
    // Only the conflict code means "endpoint of another user"; other 409s
    // (push_limit) are not retried.
    if (!(e instanceof ApiError) || e.code !== 'conflict') throw e;
    await attempt();
  }
  return true;
}

/** How long a sign-out waits for the browser to drop its push subscription. */
export const DROP_TIMEOUT_MS = 3000;

/**
 * Drops this browser's push subscription without asking the core (the core
 * removes the client's rows at sign-out itself). Best effort and quick: at
 * sign-out there may be no worker, and it must never block (at most
 * DROP_TIMEOUT_MS).
 */
export async function dropBrowserSubscription(): Promise<void> {
  const drop = async () => {
    try {
      if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
      const reg = await navigator.serviceWorker.getRegistration();
      await (await reg?.pushManager?.getSubscription())?.unsubscribe();
    } catch {
      /* nothing to do */
    }
  };
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<void>((resolve) => {
    timer = setTimeout(resolve, DROP_TIMEOUT_MS);
  });
  try {
    await Promise.race([drop(), timeout]);
  } finally {
    clearTimeout(timer);
  }
}

/** Removes the core's subscription and this browser's. */
export async function unsubscribePush(id: string): Promise<void> {
  await request('DELETE', `/me/push-subscriptions/${encodeURIComponent(id)}`);
  const sub = await currentBrowserSubscription();
  await sub?.unsubscribe();
}

export async function testPush(id: string): Promise<void> {
  await request('POST', `/me/push-subscriptions/${encodeURIComponent(id)}/test`);
}

export async function removePushSub(id: string): Promise<void> {
  await request('DELETE', `/me/push-subscriptions/${encodeURIComponent(id)}`);
}
