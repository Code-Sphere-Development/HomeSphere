import { MAX_CATALOG_BYTES } from './sandbox/protocol';
import { get } from 'svelte/store';
import { API_BASE, request } from './api';
import { locale, t } from './i18n';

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
  /** Where its translation files lie (<url>/<lang>.json); absent = none. */
  translations_url?: string;
  /** The page the "Gerät hinzufügen" dialog opens (ui.add_device). */
  add_device_page?: string;
  /** The plugin's brand logo (GET /plugins/<id>/logo); absent = none. Show it only via <img> (PluginLogo). */
  logo_url?: string;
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

/** The languages a plugin's translation files may come in (plugins.TranslationLanguages). */
const PLUGIN_LANGUAGES = ['de', 'en'] as const;

/** The catalog of the plugin whose page is open, by language (one plugin page at a time). */
let pluginCatalog: Record<string, Record<string, string>> = {};

/**
 * Loads the translation files of the plugin whose page opens, before its
 * script runs. A missing or broken file leaves that language out; the
 * keys then fall back to the core's catalog.
 */
export async function loadPluginTranslations(plugin: PluginUI, fetcher: typeof fetch = fetch): Promise<void> {
  pluginCatalog = await fetchPluginCatalog(plugin, fetcher);
}

/** The plugin's translation files by language (what loadPluginTranslations keeps); empty without any. */
export async function fetchPluginCatalog(plugin: PluginUI, fetcher: typeof fetch = fetch): Promise<Record<string, Record<string, string>>> {
  const base = plugin.translations_url;
  if (!base || !base.startsWith(`${API_BASE}/plugins/${encodeURIComponent(plugin.plugin_id)}/assets/`)) return {};
  const loaded: Record<string, Record<string, string>> = {};
  await Promise.all(
    PLUGIN_LANGUAGES.map(async (lang) => {
      try {
        const res = await fetcher(`${base}/${lang}.json`, { credentials: 'same-origin' });
        if (!res.ok) return;
        // Bounded before parsing: a translation file larger than the
        // frame accepts is not read into memory as an object at all.
        const len = Number(res.headers.get('content-length') ?? '0');
        if (len > MAX_CATALOG_BYTES) return;
        const text = await res.text();
        if (text.length > MAX_CATALOG_BYTES) return;
        const msgs: unknown = JSON.parse(text);
        if (!msgs || typeof msgs !== 'object' || Array.isArray(msgs)) return;
        loaded[lang] = Object.fromEntries(Object.entries(msgs).filter(([, v]) => typeof v === 'string')) as Record<string, string>;
      } catch {
        // no catalog for this language
      }
    })
  );
  return loaded;
}

/** A key from the open plugin's catalog (current language, then German, English), else the core's. */
export function pluginT(key: string): string {
  for (const lang of [get(locale), 'de', 'en']) {
    const msg = pluginCatalog[lang]?.[key];
    if (msg !== undefined && Object.hasOwn(pluginCatalog[lang], key)) return msg;
  }
  return t(key);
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
    // The open plugin's own catalog first, then the core's; keys neither
    // knows come back unchanged, so a plugin page falls back to its own text.
    t(key: string): string {
      return pluginT(String(key));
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
