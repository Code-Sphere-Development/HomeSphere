/**
 * The protocol between the platform and a sandbox frame (spec 10.3). The
 * platform hands the frame one end of a MessageChannel; everything runs
 * over that port, nothing over window messages.
 *
 * frame → platform: requests {id, op, args}, answered {id, ok, result|error[, code]}; code is
 * the machine-readable code of a failed call (see validErrorCode), when there is one.
 * platform → frame: pushes {push, data} (props, theme, state), unanswered.
 *
 * This file is shared by both sides: it must not import anything of the
 * app (the runtime bundle is built without SvelteKit).
 */

/** The requests a frame may send. */
export const OPS = [
  'state',
  'subscribe',
  'unsubscribe',
  'command',
  'history',
  'snapshotUrl',
  'openDetails',
  'pluginAction',
  'navigate',
  'openExternal',
  'resize',
  'ready',
  'error'
] as const;
export type Op = (typeof OPS)[number];

/** The pushes the platform sends. */
export const PUSHES = ['props', 'theme', 'state'] as const;
export type Push = (typeof PUSHES)[number];

/** The message that hands the frame its port (posted to the frame's window). */
export const INIT_TYPE = 'smarthome:init';

/** Largest message (serialized as JSON) the platform accepts. */
export const MAX_MESSAGE = 65536;
/** Messages per second the platform accepts; more are dropped. */
export const MAX_RATE = 50;
/** Sustained overload this long reloads the frame. */
export const OVERLOAD_RELOAD_MS = 5000;
/** The height a plugin page's frame may take at most. */
export const MAX_PAGE_HEIGHT = 20000;

/** A request of the frame. */
export interface Request {
  id: number;
  op: Op;
  args: Record<string, unknown>;
}

/** The answer to a request. */
export type Response =
  | { id: number; ok: true; result: unknown }
  | { id: number; ok: false; error: string; code?: string };

/** A machine-readable error code as the frame may be given one ("plugin_login_failed"). */
export const ERROR_CODE_RE = /^[a-z][a-z0-9_]{0,63}$/;

/** The code if it is a valid error code, else undefined. Used by both sides. */
export function validErrorCode(v: unknown): string | undefined {
  return typeof v === 'string' && ERROR_CODE_RE.test(v) ? v : undefined;
}

/** A push of the platform. */
export interface PushMessage {
  push: Push;
  data: unknown;
}

/** The theme as the platform sends it: CSS custom properties and colour scheme. */
export interface ThemeData {
  vars: Record<string, string>;
  scheme: 'light' | 'dark';
}

/** What the init message carries besides its port. */
export interface InitData {
  type: typeof INIT_TYPE;
  kind: 'page' | 'widget';
  /** The module, relative to the origin's assets ("ui/page.js"). */
  script: string;
  element: string;
  lang: string;
  theme: ThemeData;
  /** Pages: the plugin's translations by language ("de", "en"), see sanitizeCatalog. */
  messages?: Catalog;
}

/** A plugin's translations: language → key → text. */
export type Catalog = Record<string, Record<string, string>>;

/** Largest catalog (per language, as JSON) the frame is given; the core caps the files alike. */
export const MAX_CATALOG_BYTES = 64 * 1024;
/** The languages a catalog may hold. */
const CATALOG_LANGS = ['de', 'en'] as const;

/**
 * Reduces anything to a catalog the frame may be given: only the known
 * languages, only string values, and a language whose strings exceed
 * MAX_CATALOG_BYTES is left out altogether. Used by both sides.
 */
export function sanitizeCatalog(raw: unknown): Catalog {
  const out: Catalog = Object.create(null);
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return out;
  for (const lang of CATALOG_LANGS) {
    if (!Object.hasOwn(raw, lang)) continue;
    const msgs = (raw as Record<string, unknown>)[lang];
    if (typeof msgs !== 'object' || msgs === null || Array.isArray(msgs)) continue;
    // Null prototypes throughout; the size is counted while copying, so an
    // oversized catalog is dropped without building it completely.
    const clean: Record<string, string> = Object.create(null);
    let size = 0;
    let fits = true;
    for (const [k, v] of Object.entries(msgs)) {
      if (typeof v !== 'string') continue;
      size += k.length + v.length + 6;
      if (size > MAX_CATALOG_BYTES) {
        fits = false;
        break;
      }
      clean[k] = v;
    }
    if (fits) out[lang] = clean;
  }
  return out;
}

/** The data of the `state` push: the current state of one bound capability. */
export interface StatePush {
  capId: string;
  state: unknown;
}

const MAX_ID_LEN = 200;
const MAX_TEXT = 1000;
const MAX_CAP_IDS = 64;
/** Longest external URL a page may ask to open. */
export const MAX_EXTERNAL_URL = 2048;

type Args = Record<string, unknown>;

const isObject = (v: unknown): v is Args => typeof v === 'object' && v !== null && !Array.isArray(v);
const isId = (v: unknown): v is string => typeof v === 'string' && v.length > 0 && v.length <= MAX_ID_LEN;
const isText = (v: unknown, max = MAX_TEXT): v is string => typeof v === 'string' && v.length <= max;

/**
 * A path on the platform's own origin: starts with one "/", no second "/"
 * or "\\" after it (protocol-relative), no backslash, whitespace or control
 * characters. The platform still resolves and checks it (see navigateTarget).
 */
function isLocalPath(v: unknown): boolean {
  return isText(v, 2048) && /^\/(?![/\\])/.test(v) && !/[\s\x00-\x1f\x7f\\]/.test(v);
}

/** Accepts exactly the keys of shape (each check must pass; optional keys may be absent). */
function shape(fields: Record<string, (v: unknown) => boolean>, optional: string[] = []) {
  return (args: Args): boolean => {
    // Own keys only: inherited names (toString, __proto__) are not fields.
    for (const k of Object.keys(args)) if (!Object.hasOwn(fields, k)) return false;
    for (const [k, ok] of Object.entries(fields)) {
      if (!Object.hasOwn(args, k)) {
        if (optional.includes(k)) continue;
        return false;
      }
      if (!ok(args[k])) return false;
    }
    return true;
  };
}

const capOnly = shape({ capId: isId });

/** The argument schema of every op. */
const VALIDATORS: Record<Op, (args: Args) => boolean> = {
  state: capOnly,
  subscribe: shape({ capIds: (v) => Array.isArray(v) && v.length > 0 && v.length <= MAX_CAP_IDS && v.every(isId) }),
  unsubscribe: shape({ capIds: (v) => Array.isArray(v) && v.length > 0 && v.length <= MAX_CAP_IDS && v.every(isId) }),
  command: shape({ capId: isId, name: isId, args: isObject }, ['args']),
  history: shape({ capId: isId, range: (v) => v === '1h' || v === '24h' || v === '7d' }),
  snapshotUrl: capOnly,
  openDetails: capOnly,
  // plugin: what the page passed as its plugin ID (the platform sets its own).
  pluginAction: shape({ plugin: isId, action: isId, payload: () => true }, ['plugin', 'payload']),
  navigate: shape({ path: isLocalPath }),
  // url is checked again by the platform (externalTarget); gesture: the frame saw a user activation.
  openExternal: shape({ url: (v) => isText(v, MAX_EXTERNAL_URL), gesture: (v) => typeof v === 'boolean' }),
  resize: shape({ height: (v) => typeof v === 'number' && Number.isFinite(v) && v >= 0 }),
  ready: shape({}),
  error: shape({ message: (v) => isText(v) }, ['message'])
};

export function isOp(v: unknown): v is Op {
  return typeof v === 'string' && (OPS as readonly string[]).includes(v);
}

/**
 * Checks a raw message of the frame: a request {id, op, args} with a known
 * op and arguments that fit its schema. Returns the request or the error
 * to answer with (id null: the message cannot be answered).
 */
export function parseRequest(raw: unknown): { req: Request } | { id: number | null; error: string } {
  if (!isObject(raw) || !Number.isSafeInteger(raw.id) || (raw.id as number) < 0) return { id: null, error: 'invalid_message' };
  const id = raw.id as number;
  for (const k of Object.keys(raw)) if (k !== 'id' && k !== 'op' && k !== 'args') return { id, error: 'invalid_message' };
  if (!isOp(raw.op)) return { id, error: 'unknown_op' };
  const args = raw.args === undefined ? {} : raw.args;
  if (!isObject(args) || !VALIDATORS[raw.op](args)) return { id, error: 'invalid_args' };
  return { req: { id, op: raw.op, args } };
}

/**
 * The size of a message as JSON (what the limit counts); Infinity for
 * anything that is not plain data (cycles, functions are left out by
 * JSON, BigInt throws).
 */
export function messageSize(raw: unknown): number {
  try {
    const s = JSON.stringify(raw);
    return s === undefined ? Infinity : s.length;
  } catch {
    return Infinity;
  }
}

/** A module path relative to the assets directory: plain segments, a .js file. */
export const SCRIPT_RE = /^(?:[A-Za-z0-9_][A-Za-z0-9._-]*\/)*[A-Za-z0-9_][A-Za-z0-9._-]*\.js$/;

/** A valid custom element name (as the core checks it). */
export const ELEMENT_NAME_RE = /^[a-z][a-z0-9._]*-[a-z0-9._-]*$/;

/** The CSS custom property names the frame accepts. */
export const THEME_VAR_RE = /^--[a-z0-9-]{1,64}$/;

/**
 * Where a page of plugin may send the platform: the resolved path (with
 * query and fragment) if path stays on origin and, after normalization,
 * below /p/<plugin>/; null otherwise.
 */
export function navigateTarget(path: unknown, plugin: string, origin: string): string | null {
  if (!isLocalPath(path)) return null;
  let u: URL;
  try {
    u = new URL(path as string, origin);
  } catch {
    return null;
  }
  if (u.origin !== new URL(origin).origin) return null;
  // Percent escapes could hide dot segments or slashes from the check.
  if (/%2e|%2f|%5c/i.test(u.pathname)) return null;
  if (!u.pathname.startsWith(`/p/${encodeURIComponent(plugin)}/`)) return null;
  return u.pathname + u.search + u.hash;
}
