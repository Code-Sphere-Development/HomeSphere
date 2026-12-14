import { ApiError } from '../api';
import { MAX_MESSAGE, MAX_RATE, OVERLOAD_RELOAD_MS, messageSize, parseRequest, validErrorCode, type Op, type Push } from './protocol';

/**
 * The platform's end of a sandbox frame's port (spec 10.3). Every message
 * of the frame is checked before a handler sees it: its size, the rate,
 * the op against the fixed list and the arguments against the op's schema.
 * The frame reaches nothing but the handlers it is given; an op without a
 * handler is refused.
 *
 * Only the port is listened to: the frame's code can post to the app's
 * window too, and such messages are never read (Review Focus 2).
 */

/** What the frame may ask, per op (arguments already validated). */
export type BridgeHandlers = Partial<Record<Op, (args: Record<string, unknown>) => unknown>>;

export interface BridgeOptions {
  /** The clock (tests). */
  now?: () => number;
  /** Called once when the frame stayed over the rate for OVERLOAD_RELOAD_MS. */
  onOverload?: () => void;
}

export interface Bridge {
  /** Stops answering and closes the port. */
  close(): void;
  /** Sends a push (props, theme, state) to the frame. */
  push(op: Push, data: unknown): void;
}

/** The longest error text handed back to the frame. */
const MAX_ERROR = 200;

/** The text of a failure as the frame gets it (Error message, else "failed"). */
function errorText(e: unknown): string {
  const msg = e instanceof Error && e.message ? e.message : 'failed';
  return msg.slice(0, MAX_ERROR);
}

/**
 * The failure answer: the text and, only for an ApiError with a valid code,
 * that code. Nothing else of the error (status, class) leaves the app.
 */
function failure(id: number, e: unknown): { id: number; ok: false; error: string; code?: string } {
  const code = e instanceof ApiError ? validErrorCode(e.code) : undefined;
  return code === undefined ? { id, ok: false, error: errorText(e) } : { id, ok: false, error: errorText(e), code };
}

export function createBridge(port: MessagePort, handlers: BridgeHandlers, opts: BridgeOptions = {}): Bridge {
  const now = opts.now ?? Date.now;
  let closed = false;
  // Rate: messages in the current one-second window; overloadSince is the
  // start of an unbroken run of windows over the rate.
  let windowStart = -Infinity;
  let count = 0;
  let windowOver = false;
  let overloadSince: number | null = null;
  let overloadReported = false;

  const post = (msg: unknown) => {
    if (closed) return;
    try {
      port.postMessage(msg);
    } catch {
      // The result could not be cloned: the frame gets a plain refusal.
      const id = (msg as { id?: unknown }).id;
      if (typeof id === 'number') port.postMessage({ id, ok: false, error: 'failed' });
    }
  };

  /** Counts a message; false when it is over the rate and must be dropped. */
  const admit = (): boolean => {
    const t = now();
    if (t - windowStart >= 1000) {
      // A window under the rate (or a gap) ends the overload run.
      const contiguous = t - windowStart < 2000;
      if (!windowOver || !contiguous) overloadSince = null;
      windowStart = t;
      count = 0;
      windowOver = false;
    }
    count++;
    if (count <= MAX_RATE) return true;
    windowOver = true;
    overloadSince ??= windowStart;
    if (!overloadReported && t - overloadSince >= OVERLOAD_RELOAD_MS) {
      overloadReported = true;
      opts.onOverload?.();
    }
    return false;
  };

  const onMessage = (ev: MessageEvent) => {
    if (closed || !admit()) return;
    const raw: unknown = ev.data;
    if (messageSize(raw) > MAX_MESSAGE) {
      const id = (raw as { id?: unknown } | null)?.id;
      if (Number.isSafeInteger(id)) post({ id, ok: false, error: 'too_large' });
      return;
    }
    const parsed = parseRequest(raw);
    if (!('req' in parsed)) {
      if (parsed.id !== null) post({ id: parsed.id, ok: false, error: parsed.error });
      return;
    }
    const { id, op, args } = parsed.req;
    const handler = handlers[op];
    if (!handler) {
      post({ id, ok: false, error: 'unsupported_op' });
      return;
    }
    let result: Promise<unknown>;
    try {
      result = Promise.resolve(handler(args));
    } catch (e) {
      result = Promise.reject(e);
    }
    result.then(
      (r) => post({ id, ok: true, result: r ?? null }),
      (e) => post(failure(id, e))
    );
  };

  port.addEventListener('message', onMessage);
  port.start();

  return {
    close() {
      if (closed) return;
      closed = true;
      port.removeEventListener('message', onMessage);
      port.close();
    },
    push(op, data) {
      post({ push: op, data });
    }
  };
}
