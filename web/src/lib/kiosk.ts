import { request } from './api';

/** The kiosk settings of a client (clientView of internal/api/client_handlers.go). */
export interface KioskDim {
  from: string; // "HH:MM", local time
  to: string;
}

export const DEFAULT_IDLE_MINUTES = 5;
/** Dimming is lifted this long after the last touch. */
export const DIM_LIFT_MS = 60_000;
/** Long press in the exit corner. */
export const EXIT_PRESS_MS = 2000;
/** Opacity of the dim overlay (the screen stays readable). */
export const DIM_OPACITY = 0.7;

function minutes(hhmm: string): number | null {
  const m = /^(\d{2}):(\d{2})$/.exec(hhmm);
  if (!m) return null;
  const h = Number(m[1]);
  const min = Number(m[2]);
  return h < 24 && min < 60 ? h * 60 + min : null;
}

/** Whether `now` (local time) lies in [from, to); the window may cross midnight. Invalid or empty windows never match. */
export function inDimWindow(now: Date, dim: KioskDim | null | undefined): boolean {
  if (!dim) return false;
  const from = minutes(dim.from);
  const to = minutes(dim.to);
  if (from === null || to === null || from === to) return false;
  const cur = now.getHours() * 60 + now.getMinutes();
  return from < to ? cur >= from && cur < to : cur >= from || cur < to;
}

export interface KioskOptions {
  idleMinutes: number;
  startPath: string;
  dim?: KioskDim | null;
  now?: () => Date;
  /** Goes to a path (SvelteKit's goto); default: a full page load. */
  navigate?: (path: string) => void;
  /** The current path; idle does nothing on the start page itself. */
  currentPath?: () => string;
}

const ACTIVITY = ['pointerdown', 'pointermove', 'keydown'] as const;

/**
 * Starts the kiosk behaviour: back to the start page after idleMinutes without
 * input, the screen kept awake (Wake Lock, where supported), a dim overlay
 * within the dim window (a touch lifts it for 60 s). Returns the stop function.
 */
export function startKiosk(opts: KioskOptions): () => void {
  const now = opts.now ?? (() => new Date());
  const navigate = opts.navigate ?? ((p: string) => location.assign(p));
  const idleMs = Math.max(1, opts.idleMinutes) * 60_000;
  let stopped = false;

  // --- idle return ---
  let idleTimer: ReturnType<typeof setTimeout> | undefined;
  const armIdle = () => {
    clearTimeout(idleTimer);
    idleTimer = setTimeout(() => {
      if (!opts.currentPath || opts.currentPath() !== opts.startPath) navigate(opts.startPath);
      armIdle();
    }, idleMs);
  };

  // --- dimming ---
  let liftedUntil = 0;
  let overlay: HTMLDivElement | undefined;
  let dimTimer: ReturnType<typeof setTimeout> | undefined;
  const updateDim = () => {
    clearTimeout(dimTimer);
    if (stopped) return;
    const t = now().getTime();
    const dimmed = inDimWindow(now(), opts.dim) && t >= liftedUntil;
    if (dimmed && !overlay) {
      overlay = document.createElement('div');
      overlay.setAttribute('data-kiosk-dim', '');
      overlay.setAttribute('aria-hidden', 'true');
      overlay.style.cssText = `position:fixed;inset:0;z-index:40;background:#000;pointer-events:none;opacity:${DIM_OPACITY}`;
      document.body.appendChild(overlay);
    } else if (!dimmed && overlay) {
      overlay.remove();
      overlay = undefined;
    }
    // Re-check when a lift ends, else every 30 s (window start and end).
    dimTimer = setTimeout(updateDim, t < liftedUntil ? liftedUntil - t : 30_000);
  };

  const onActivity = (e: Event) => {
    armIdle();
    if (e.type === 'pointerdown' && opts.dim) {
      liftedUntil = now().getTime() + DIM_LIFT_MS;
      updateDim();
    }
  };

  // --- wake lock ---
  let lock: WakeLockSentinel | null = null;
  const acquire = async () => {
    try {
      if (stopped || !navigator.wakeLock || document.visibilityState === 'hidden') return;
      const l = await navigator.wakeLock.request('screen');
      if (stopped) void l.release().catch(() => {});
      else lock = l;
    } catch {
      // refused (battery saver, not allowed): the kiosk works without
    }
  };
  const onVisible = () => {
    if (document.visibilityState === 'visible') void acquire();
  };

  armIdle();
  updateDim();
  for (const ev of ACTIVITY) document.addEventListener(ev, onActivity, { passive: true });
  document.addEventListener('visibilitychange', onVisible);
  void acquire();

  return () => {
    stopped = true;
    clearTimeout(idleTimer);
    clearTimeout(dimTimer);
    overlay?.remove();
    overlay = undefined;
    for (const ev of ACTIVITY) document.removeEventListener(ev, onActivity);
    document.removeEventListener('visibilitychange', onVisible);
    void lock?.release().catch(() => {});
    lock = null;
  };
}

/** Switches kiosk mode off for a client (the exit confirmed by the user). */
export async function exitKiosk(clientId: string): Promise<void> {
  await request('PATCH', `/me/clients/${encodeURIComponent(clientId)}`, { kiosk: false });
}

/** PATCH body for the kiosk settings of a client; dim null removes the window. */
export function kioskPatch(s: { kiosk?: boolean; idle?: number; dim?: KioskDim | null }): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  if (s.kiosk !== undefined) body.kiosk = s.kiosk;
  if (s.idle !== undefined) body.kiosk_idle_minutes = s.idle;
  if (s.dim !== undefined) body.kiosk_dim = s.dim;
  return body;
}
