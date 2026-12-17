import type { BoundCapability, CapState, HistoryPoint, HistoryRange, WidgetHost } from '../widgets/contract';
import {
  ELEMENT_NAME_RE,
  INIT_TYPE,
  SCRIPT_RE,
  sanitizeCatalog,
  THEME_VAR_RE,
  validErrorCode,
  type InitData,
  type Op,
  type Response,
  type StatePush,
  type ThemeData
} from './protocol';

/**
 * The runtime script of the sandbox frame (spec 10.4), built as its own
 * bundle (vite.sandbox.config.ts) and served under the token path. It holds
 * no platform logic but the bridge: it waits for the platform's init
 * message with its port, loads the plugin's or widget's module from
 * assets/…, mounts its element and rebuilds the documented interface on
 * top of the port (WidgetHost for widgets, window.smarthome for pages).
 *
 * The frame's CSP forbids every connection, so nothing here fetches.
 */

/** The element must be defined by then (as outside the frame). */
export const DEFINE_TIMEOUT = 10_000;
/** Pages report their height at most this often. */
const RESIZE_INTERVAL_MS = 100;
/** Pages may ask to open an external page at most this often (the platform limits it again). */
const EXTERNAL_INTERVAL_MS = 1000;

/** How the module is imported and the element awaited (replaced in tests). */
export interface RuntimeEnv {
  importModule(url: string): Promise<unknown>;
  whenDefined(element: string): Promise<unknown>;
  timeoutMs: number;
}

const browserEnv: RuntimeEnv = {
  importModule: (url) => import(/* @vite-ignore */ url),
  whenDefined: (element) => customElements.whenDefined(element),
  timeoutMs: DEFINE_TIMEOUT
};

/** The widget inputs of the `props` push (WidgetProps without host). */
interface PropsData {
  config: Record<string, unknown>;
  bound: BoundCapability[];
  size: { w: number; h: number };
  formFactor: string;
  readOnly: boolean;
}

const PROP_KEYS = ['config', 'bound', 'size', 'formFactor', 'readOnly'] as const;

/** Sets the theme's custom properties, colour scheme and language on the document. */
export function applyTheme(doc: Document, theme: unknown, lang?: unknown): void {
  const root = doc.documentElement;
  if (typeof lang === 'string' && /^[a-zA-Z-]{1,16}$/.test(lang)) root.lang = lang;
  // Pages and widgets write "font-family: inherit": without this they would
  // inherit the browser's default (serif) font instead of the platform's.
  root.style.fontFamily = 'var(--font-family, system-ui, sans-serif)';
  if (typeof theme !== 'object' || theme === null) return;
  const { vars, scheme } = theme as Partial<ThemeData>;
  if (scheme === 'light' || scheme === 'dark') root.style.colorScheme = scheme;
  if (typeof vars !== 'object' || vars === null) return;
  for (const [k, v] of Object.entries(vars)) {
    if (THEME_VAR_RE.test(k) && typeof v === 'string' && v.length <= 512) root.style.setProperty(k, v);
  }
}

/** A request/answer client on the port. */
function portClient(port: MessagePort, onPush: (push: string, data: unknown) => void) {
  let next = 1;
  const pending = new Map<number, { resolve(v: unknown): void; reject(e: Error): void }>();
  port.onmessage = (ev: MessageEvent) => {
    const m = ev.data as Partial<Response> & { push?: unknown; data?: unknown };
    if (typeof m !== 'object' || m === null) return;
    if (typeof m.push === 'string') {
      onPush(m.push, m.data);
      return;
    }
    const p = typeof m.id === 'number' ? pending.get(m.id) : undefined;
    if (!p) return;
    pending.delete(m.id as number);
    if (m.ok) p.resolve((m as { result: unknown }).result);
    else {
      const err = new Error(String((m as { error?: unknown }).error ?? 'failed'));
      // The code is input like the text: only a well-formed one is attached.
      const code = validErrorCode((m as { code?: unknown }).code);
      if (code !== undefined) (err as Error & { code?: string }).code = code;
      p.reject(err);
    }
  };
  return {
    call(op: Op, args: Record<string, unknown> = {}): Promise<unknown> {
      const id = next++;
      return new Promise((resolve, reject) => {
        pending.set(id, { resolve, reject });
        port.postMessage({ id, op, args });
      });
    },
    /** A request whose answer nobody waits for. */
    send(op: Op, args: Record<string, unknown> = {}): void {
      this.call(op, args).catch(() => {});
    }
  };
}

type Client = ReturnType<typeof portClient>;

/**
 * The WidgetHost inside the frame: the same interface as outside, answered
 * by the platform's host of the widget instance over the port. state() is
 * served from the states the platform pushes; stream() is null (no live
 * video in the frame, the widget falls back to snapshots).
 */
export function createFrameHost(
  client: Pick<Client, 'call'>,
  getBound: () => BoundCapability[],
  states: Map<string, CapState>,
  listeners: Set<(capId: string, state: CapState) => void>,
  getLang: () => string,
  base: string
): WidgetHost {
  const check = (capId: string) => {
    if (typeof capId !== 'string' || !getBound().some((b) => b.cap.id === capId)) throw new Error('not_allowed');
  };
  const checked = <T>(capId: string, fn: () => Promise<T>): Promise<T> => {
    try {
      check(capId);
    } catch (e) {
      return Promise.reject(e);
    }
    return fn();
  };
  return Object.freeze({
    state(capId: string) {
      check(capId);
      return states.get(capId);
    },
    subscribe(capIds: string[], cb: (capId: string, state: CapState) => void) {
      const ids = new Set(capIds);
      ids.forEach(check);
      const l = (id: string, s: CapState) => {
        if (ids.has(id)) cb(id, s);
      };
      listeners.add(l);
      return () => {
        listeners.delete(l);
      };
    },
    command(capId: string, name: string, args: Record<string, unknown> = {}) {
      return checked(capId, async () => {
        await client.call('command', { capId, name, args });
      });
    },
    history(capId: string, range: HistoryRange) {
      return checked(capId, async () => (await client.call('history', { capId, range })) as HistoryPoint[]);
    },
    snapshotUrl(capId: string) {
      check(capId);
      return new URL(`snapshot/${encodeURIComponent(capId)}`, base).href;
    },
    stream() {
      return null;
    },
    openDetails(capId: string) {
      check(capId);
      client.call('openDetails', { capId }).catch(() => {});
    },
    // The platform's catalog is not in the frame: like an unknown key
    // outside, the key comes back (with its parameters filled in).
    t(key: string, params?: Record<string, string | number>) {
      const msg = String(key);
      if (!params) return msg;
      return msg.replace(/\{(\w+)\}/g, (whole, name: string) => (name in params ? String(params[name]) : whole));
    },
    get locale() {
      return getLang();
    }
  });
}

/**
 * Starts the runtime in win: waits for the init message from the parent
 * window (the first one only, which must carry a port) and runs the frame.
 */
export function startRuntime(win: Window = window, env: RuntimeEnv = browserEnv): void {
  const onInit = (ev: MessageEvent) => {
    const d = ev.data as Partial<InitData> | null;
    if (ev.source !== win.parent || typeof d !== 'object' || d === null || d.type !== INIT_TYPE || !ev.ports[0]) return;
    win.removeEventListener('message', onInit);
    runFrame(win, d, ev.ports[0], env);
  };
  win.addEventListener('message', onInit);
}

/** Runs one frame after its init message. Exported for tests. */
export function runFrame(win: Window, init: Partial<InitData>, port: MessagePort, env: RuntimeEnv = browserEnv): void {
  const doc = win.document;
  // Only a plain language tag ("de", "en", "de-AT"): it selects a catalog.
  const validLang = (v: unknown): v is string => typeof v === 'string' && /^[a-z]{2}(-[A-Za-z]{2})?$/.test(v);
  let lang = validLang(init.lang) ? init.lang.slice(0, 2) : 'de';
  const states = new Map<string, CapState>();
  const listeners = new Set<(capId: string, state: CapState) => void>();
  let props: PropsData | null = null;
  let el: (HTMLElement & Record<string, unknown>) | null = null;
  let host: WidgetHost | null = null;

  // A setter that throws is a crash of the widget: the platform shows its error tile.
  const setProps = () => {
    if (!el || !props || !host) return;
    try {
      for (const k of PROP_KEYS) el[k] = props[k];
      if (el.host !== host) el.host = host;
    } catch (e) {
      fail(e instanceof Error && e.message ? e.message : 'widget error');
    }
  };

  const client = portClient(port, (push, data) => {
    if (push === 'theme') {
      const t = data as { lang?: unknown } & Partial<ThemeData>;
      if (validLang(t?.lang)) lang = t.lang.slice(0, 2);
      applyTheme(doc, t, t?.lang);
    } else if (push === 'props' && typeof data === 'object' && data !== null) {
      props = data as PropsData;
      if (!Array.isArray(props.bound)) props.bound = [];
      setProps();
      mountWidget();
    } else if (push === 'state' && typeof data === 'object' && data !== null) {
      const { capId, state } = data as StatePush;
      if (typeof capId !== 'string') return;
      states.set(capId, state as CapState);
      for (const l of [...listeners]) {
        try {
          l(capId, state as CapState);
        } catch (e) {
          console.error(e);
        }
      }
    }
  });

  // The first failure is reported (the platform then drops the frame).
  let failed = false;
  const fail = (message: string) => {
    if (failed) return;
    failed = true;
    client.send('error', { message: String(message).slice(0, 1000) });
  };
  // Uncaught errors of the frame's code count as a crash.
  win.addEventListener('error', (ev: ErrorEvent) => fail(ev.message || 'error'));
  win.addEventListener('unhandledrejection', (ev: PromiseRejectionEvent) =>
    fail(ev.reason instanceof Error && ev.reason.message ? ev.reason.message : 'unhandled rejection')
  );

  applyTheme(doc, init.theme, lang);
  const root = doc.documentElement;
  root.style.margin = '0';
  const body = doc.body ?? root.appendChild(doc.createElement('body'));
  body.style.margin = '0';

  // Copied and bounded again: the init message is data of the platform, but cheap to check.
  const messages = sanitizeCatalog(init.messages);

  const kind = init.kind;
  const script = init.script;
  const element = init.element;
  if ((kind !== 'page' && kind !== 'widget') || typeof script !== 'string' || !SCRIPT_RE.test(script) || typeof element !== 'string' || !ELEMENT_NAME_RE.test(element)) {
    fail('invalid init');
    return;
  }

  const base = new URL('.', doc.baseURI).href;
  let defined = false;

  // A widget is mounted once its element is defined and its inputs arrived:
  // the element sees them when it is connected (as with the adapter).
  function mountWidget() {
    if (kind !== 'widget' || el || !defined || !props) return;
    host = createFrameHost(client, () => props?.bound ?? [], states, listeners, () => lang, base);
    el = doc.createElement(element as string) as HTMLElement & Record<string, unknown>;
    el.style.display = 'block';
    el.style.height = '100%';
    setProps();
    root.style.height = '100%';
    body.style.height = '100%';
    body.replaceChildren(el);
    client.send('ready');
  }

  // A page's script may use window.smarthome while its module is evaluated
  // (top-level code), so the bridge is in place before the import.
  let lastExternal = -Infinity;
  function definePageBridge() {
    const bridge = Object.freeze({
      // Same signature as outside the frame; the platform uses its own plugin ID.
      pluginAction(pluginId: string, action: string, payload?: unknown): Promise<unknown> {
        const args: Record<string, unknown> = { plugin: String(pluginId), action: String(action) };
        if (payload !== undefined) args.payload = payload;
        return client.call('pluginAction', args);
      },
      // Same lookup as pluginT outside: the plugin's catalog in the current
      // language, German, English; the core's catalog is not in the frame,
      // so an unknown key comes back unchanged.
      t(key: string): string {
        const k = String(key);
        for (const l of [lang, 'de', 'en']) {
          if (!Object.hasOwn(messages, l)) continue;
          const m = messages[l];
          if (m !== undefined && Object.hasOwn(m, k)) return String(m[k]);
        }
        return k;
      },
      navigate(path: string): Promise<unknown> {
        return client.call('navigate', { path: String(path) });
      },
      // Opens an external https page in a new tab, after the user confirmed
      // its host name in the platform. Only as the reaction to a click or
      // key press (user activation); resolves with {opened}.
      openExternal(url: string): Promise<unknown> {
        const t = Date.now();
        if (t - lastExternal < EXTERNAL_INTERVAL_MS) return Promise.reject(new Error('rate_limited'));
        lastExternal = t;
        const activation = win.navigator?.userActivation;
        // Without the API the frame cannot tell; the platform checks its own activation and asks anyway.
        const gesture = activation ? activation.isActive : true;
        if (!gesture) return Promise.reject(new Error('gesture_required'));
        return client.call('openExternal', { url: String(url), gesture });
      }
    });
    Object.defineProperty(win, 'smarthome', { value: bridge, writable: false, configurable: false, enumerable: false });
  }

  function mountPage() {
    // Margins of the content stay inside the body, so its height is the page's.
    body.style.display = 'flow-root';
    body.replaceChildren(doc.createElement(element as string));
    let last = -1;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const report = () => {
      timer = null;
      const h = Math.ceil(body.getBoundingClientRect().height);
      if (h === last) return;
      last = h;
      client.send('resize', { height: h });
    };
    const schedule = () => {
      timer ??= setTimeout(report, RESIZE_INTERVAL_MS);
    };
    if (typeof ResizeObserver === 'function') new ResizeObserver(schedule).observe(body);
    report();
    client.send('ready');
  }

  if (kind === 'page') definePageBridge();
  let timer: ReturnType<typeof setTimeout> | undefined;
  env
    .importModule(new URL(`assets/${script}`, base).href)
    .then(() =>
      Promise.race([
        env.whenDefined(element),
        new Promise((_, reject) => {
          timer = setTimeout(() => reject(new Error('element not defined')), env.timeoutMs);
        })
      ])
    )
    .then(() => {
      defined = true;
      if (kind === 'page') mountPage();
      else mountWidget();
    })
    .catch((e: unknown) => fail(e instanceof Error ? e.message : 'load failed'))
    .finally(() => clearTimeout(timer));
}

// In the frame (and only there) the runtime starts by itself.
if (typeof window !== 'undefined' && window.parent !== window) startRuntime();
