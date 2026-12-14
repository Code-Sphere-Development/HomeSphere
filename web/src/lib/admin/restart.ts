import { request } from '$lib/api';

/**
 * Waits until the core is reachable again after a restore (the process
 * exits and is started anew by its supervisor). The old process may still
 * answer for a moment, so "reachable" counts only after it was seen down,
 * or after minUpMs without ever going down (the restart was too quick to see).
 */
export async function waitForRestart(opts: {
  probe: () => Promise<boolean>;
  sleep: (ms: number) => Promise<void>;
  now: () => number;
  intervalMs?: number;
  minUpMs?: number;
  timeoutMs?: number;
}): Promise<boolean> {
  const interval = opts.intervalMs ?? 2000;
  const minUp = opts.minUpMs ?? 15000;
  const timeout = opts.timeoutMs ?? 180000;
  const start = opts.now();
  let seenDown = false;
  while (opts.now() - start < timeout) {
    await opts.sleep(interval);
    const up = await opts.probe();
    if (!up) seenDown = true;
    else if (seenDown || opts.now() - start >= minUp) return true;
  }
  return false;
}

/**
 * waitForRestart for a page: probes a light endpoint of the core
 * (/auth/state) with the real clock. opts override the defaults (timeoutMs
 * 180000, interval 2 s).
 */
export function waitForCoreRestart(opts: { timeoutMs?: number; intervalMs?: number; minUpMs?: number } = {}): Promise<boolean> {
  return waitForRestart({
    ...opts,
    probe: async () => {
      try {
        await request('GET', '/auth/state');
        return true;
      } catch {
        return false;
      }
    },
    sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
    now: () => Date.now()
  });
}
