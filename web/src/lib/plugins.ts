import { API_BASE, request } from './api';
import { t } from './i18n';

export type LocalizedText = Record<string, string>;

/** pluginPageView of internal/api/plugin_handlers.go. */
export interface PluginPage {
  id: string;
  title: LocalizedText;
  icon: string;
  element: string;
  script_url: string;
}

/** pluginUIView: what a plugin offers the current user. */
export interface PluginUI {
  plugin_id: string;
  name: LocalizedText;
  pages: PluginPage[];
  actions: { id: string; min: string }[];
  /** The plugin's dashboard widget types (p-<plugin>-<type>; loaded via GET /widgets). */
  widgets?: string[];
  /** The plugin's pages run in the sandbox frame (a market plugin). */
  sandboxed?: boolean;
}

/** The text in lang, falling back to German, English, then any (as the core does). */
export function localized(text: LocalizedText | undefined, lang: string): string {
  if (!text) return '';
  for (const l of [lang, 'de', 'en']) if (text[l]) return text[l];
  return Object.values(text).find((s) => s) ?? '';
}

/** GET /plugins: only plugins (and pages) the user may use are listed. */
export async function loadPluginUIs(): Promise<PluginUI[]> {
  return (await request<{ plugins: PluginUI[] }>('GET', '/plugins')).plugins;
}

const ELEMENT_RE = /^[a-z][a-z0-9._]*-[a-z0-9._-]*$/;

/**
 * Checks a page before its script runs: the script must be one of the
 * plugin's own UI files served by the core, and the element a valid custom
 * element name. Returns the script URL or null.
 */
export function pageScript(pluginId: string, page: PluginPage): string | null {
  const url = assetScript(page.script_url, `${API_BASE}/plugins/${encodeURIComponent(pluginId)}/assets/`);
  if (url === null || !ELEMENT_RE.test(page.element)) return null;
  return url;
}

/**
 * Checks a script URL before it is imported: a same-origin path below
 * prefix (a directory of files the core serves), ending in .js, without
 * query, fragment, dot segments or anything the URL parser could
 * reinterpret. Returns the path or null.
 */
export function assetScript(raw: unknown, prefix: string): string | null {
  // Nothing the URL parser could reinterpret: whitespace, control chars,
  // backslashes and percent escapes (no %2e dot segments).
  if (typeof raw !== 'string' || /[\s\x00-\x1f\x7f\\%]/.test(raw)) return null;
  let u: URL;
  try {
    u = new URL(raw, location.origin);
  } catch {
    return null;
  }
  if (u.origin !== location.origin || u.search || u.hash) return null;
  if (!u.pathname.startsWith(prefix) || !u.pathname.endsWith('.js')) return null;
  if (u.pathname.slice(prefix.length).split('/').some((seg) => seg === '' || seg === '.' || seg === '..')) return null;
  return u.pathname;
}

/** The API plugin pages get: window.smarthome (frozen, not replaceable). */
export interface SmarthomeBridge {
  pluginAction(pluginId: string, action: string, payload?: unknown): Promise<unknown>;
  t(key: string): string;
}

export function createBridge(): SmarthomeBridge {
  return Object.freeze({
    async pluginAction(pluginId: string, action: string, payload?: unknown): Promise<unknown> {
      const res = await request<{ result: unknown }>(
        'POST',
        `/plugins/${encodeURIComponent(pluginId)}/actions/${encodeURIComponent(action)}`,
        payload ?? {}
      );
      return res.result;
    },
    // The core's catalog; keys it does not know come back unchanged, so a
    // plugin page falls back to its own text.
    t(key: string): string {
      return t(String(key));
    }
  });
}

/*
 * Plugin page code runs as a module in the app's own origin. A module stays
 * loaded for the rest of the page's life, so the app reloads the page when
 * the user leaves a plugin page (see markPluginPageLoaded). This is a
 * stopgap for the built-in plugins: before third-party plugins (marketplace,
 * Spec section 9) their UI must move into a sandboxed iframe or a separate
 * origin.
 */
let loadedPluginPage: string | null = null;

/** Records that plugin code was loaded for the page at path. */
export function markPluginPageLoaded(path: string): void {
  loadedPluginPage = path;
}

/**
 * Whether navigating to path must reload the whole app, dropping plugin
 * code loaded before (true for every path but the plugin page itself).
 */
export function needsReloadAfterPlugin(path: string): boolean {
  return loadedPluginPage !== null && loadedPluginPage !== path;
}

/** Installs window.smarthome once; it cannot be replaced afterwards. */
export function installBridge(w: Window & { smarthome?: SmarthomeBridge } = window): void {
  if (Object.getOwnPropertyDescriptor(w, 'smarthome')) return;
  Object.defineProperty(w, 'smarthome', { value: createBridge(), writable: false, configurable: false, enumerable: false });
}
