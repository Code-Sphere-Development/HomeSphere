import { ApiError, request } from '$lib/api';

/** What the core stores (POST /client-errors); the caps match the server's. */
export interface ClientError {
  message: string;
  stack: string;
  url: string;
  user_agent: string;
}

/** At most this many reports per page load. */
export const MAX_REPORTS = 10;

const cap = (s: string, n: number) => (s.length > n ? s.slice(0, n) : s);

/**
 * Reports each distinct message once per page load, at most MAX_REPORTS in
 * all. send never throws into the caller; a failing send is dropped.
 */
export function createReporter(send: (e: ClientError) => Promise<unknown> | unknown, max = MAX_REPORTS) {
  const seen = new Set<string>();
  return function report(message: string, stack = '', url = '', userAgent = ''): boolean {
    const msg = message.trim();
    if (!msg || seen.has(msg) || seen.size >= max) return false;
    seen.add(msg);
    try {
      const r = send({ message: cap(msg, 1000), stack: cap(stack, 4000), url: cap(url, 500), user_agent: cap(userAgent, 300) });
      if (r && typeof (r as Promise<unknown>).catch === 'function') (r as Promise<unknown>).catch(() => {});
    } catch {
      // reporting must never cause an error itself
    }
    return true;
  };
}

/** Failures that say nothing about a bug of the page: no connection, signed out, throttled. */
function ignorable(reason: unknown): boolean {
  return reason instanceof ApiError && (reason.status === 0 || reason.status === 401 || reason.status === 429);
}

function describe(reason: unknown): { message: string; stack: string } {
  if (reason instanceof Error) return { message: `${reason.name}: ${reason.message}`, stack: reason.stack ?? '' };
  if (typeof reason === 'string') return { message: reason, stack: '' };
  try {
    return { message: JSON.stringify(reason) ?? String(reason), stack: '' };
  } catch {
    return { message: String(reason), stack: '' };
  }
}

/**
 * Reports uncaught errors and unhandled rejections of this window while a
 * user is signed in. Sandboxed plugin frames are separate windows and are
 * not touched. Returns the function that removes the listeners.
 */
export function installErrorReporter(signedIn: () => boolean): () => void {
  const report = createReporter((e) => request('POST', '/client-errors', e).catch(() => {}));
  const url = () => location.pathname;
  const onError = (ev: ErrorEvent) => {
    try {
      if (!signedIn()) return;
      const d = ev.error !== undefined && ev.error !== null ? describe(ev.error) : { message: ev.message, stack: '' };
      if (/^ResizeObserver loop/.test(d.message)) return;
      report(d.message, d.stack, url(), navigator.userAgent);
    } catch {
      // never throw from the reporter
    }
  };
  const onRejection = (ev: PromiseRejectionEvent) => {
    try {
      if (!signedIn() || ignorable(ev.reason)) return;
      const d = describe(ev.reason);
      report(d.message, d.stack, url(), navigator.userAgent);
    } catch {
      // never throw from the reporter
    }
  };
  window.addEventListener('error', onError);
  window.addEventListener('unhandledrejection', onRejection);
  return () => {
    window.removeEventListener('error', onError);
    window.removeEventListener('unhandledrejection', onRejection);
  };
}
