import type { Component } from 'svelte';
import { writable, type Readable } from 'svelte/store';
import { API_BASE, request } from '$lib/api';
import { assetScript } from '$lib/plugins';
import { ELEMENT_RE } from './adapter';
import type { Locale, Size, WidgetProps, WidgetSpec } from './contract';
import CustomWidget from './CustomWidget.svelte';
import { SCRIPT_RE } from '$lib/sandbox/protocol';
import { registry, specFromJSON, type Registry, type SandboxedWidget } from './registry';

/**
 * Foreign widgets (plugin widgets p-<plugin>-<type>, widget packages
 * x-<id>): the core lists them (GET /widgets); each one's script, an ES
 * module the core serves, is imported once and must define the widget's
 * custom element within 10 s. Only then is the type registered, rendered by
 * CustomWidget (adapter.ts) with the same contract as built-in widgets.
 *
 * Sandboxed widgets (every widget package, the widgets of market plugins;
 * spec 10.1) are not imported here: they are registered at once and run in
 * the sandbox frame (SandboxFrame), which loads their script itself. The
 * other foreign widgets (bundled and hand-placed plugins) run in the app's
 * origin with the signed-in user's rights.
 */

/** One entry of GET /widgets (foreignWidgetView of internal/api/widget_handlers.go). */
export interface ForeignWidgetJSON {
  type: string;
  source: 'plugin' | 'package';
  /** The plugin ID or the package ID. */
  origin: string;
  script_url: string;
  title: Record<string, string>;
  icon: string;
  element: string;
  sizes: { min: Size; max: Size; default: Record<string, Size> };
  binding: string;
  display_types?: string[];
  config_schema?: object;
  /** The widget runs in the sandbox frame. */
  sandboxed?: boolean;
}

/** The script must define its element by then (as plugin pages). */
export const DEFINE_TIMEOUT = 10_000;

/**
 * The script URL of a foreign widget, if it is a file the core serves for
 * exactly that widget's plugin or package (same origin, below its assets
 * path, a .js file, no tricks); null otherwise. The element name must be a
 * valid custom element name.
 */
export function widgetScript(w: ForeignWidgetJSON): string | null {
  if (!w || typeof w.origin !== 'string' || typeof w.type !== 'string' || typeof w.element !== 'string') return null;
  if (!ELEMENT_RE.test(w.element) || !/^[a-z][a-z0-9_-]*$/.test(w.origin)) return null;
  const prefix = assetsPrefix(w);
  return prefix === null ? null : assetScript(w.script_url, prefix);
}

/** The assets path of a foreign widget's plugin or package; null for a type not of its origin. */
function assetsPrefix(w: ForeignWidgetJSON): string | null {
  if (w.source === 'plugin' && w.type.startsWith(`p-${w.origin}-`)) return `${API_BASE}/plugins/${w.origin}/assets/`;
  if (w.source === 'package' && w.type === `x-${w.origin}`) return `${API_BASE}/widgets/${w.origin}/assets/`;
  return null;
}

/**
 * Where a sandboxed widget comes from (as widgetScript checks it): its
 * origin and its script relative to the origin's assets; null if refused.
 */
export function sandboxedWidget(w: ForeignWidgetJSON): SandboxedWidget | null {
  const url = widgetScript(w);
  const prefix = url === null ? null : assetsPrefix(w);
  if (url === null || prefix === null) return null;
  const script = url.slice(prefix.length);
  if (!SCRIPT_RE.test(script)) return null;
  return { origin: `${w.source}:${w.origin}`, script, widgetType: w.type };
}

/** The WidgetSpec of a listed foreign widget. */
export function foreignSpec(w: ForeignWidgetJSON): WidgetSpec {
  const title: Record<Locale, string> = { de: w.title.de ?? w.title.en ?? w.type, en: w.title.en ?? w.title.de ?? w.type };
  return specFromJSON(
    { type: w.type, binding: w.binding, display_types: w.display_types, sizes: w.sizes, config_schema: w.config_schema },
    title,
    w.icon || 'mdi:puzzle'
  );
}

/** How scripts are imported and elements awaited (replaced in tests). */
export interface LoaderEnv {
  importScript(url: string): Promise<unknown>;
  whenDefined(element: string): Promise<unknown>;
  timeoutMs: number;
}

const browserEnv: LoaderEnv = {
  importScript: (url) => import(/* @vite-ignore */ url),
  whenDefined: (element) => customElements.whenDefined(element),
  timeoutMs: DEFINE_TIMEOUT
};

/**
 * Loads one foreign widget and registers it. Rejects for a refused script
 * URL (nothing is imported), a failing script or an element not defined in
 * time. A type already registered is left alone. A sandboxed widget is
 * registered without importing anything.
 */
export async function loadForeignWidget(w: ForeignWidgetJSON, r: Registry = registry, env: LoaderEnv = browserEnv): Promise<void> {
  if (w?.sandboxed) {
    const sandbox = sandboxedWidget(w);
    if (sandbox === null) throw new Error('widget_refused');
    if (r.getWidget(w.type)) return;
    // Nothing runs in the app's origin: the frame loads and checks the element.
    r.registerForeign(foreignSpec(w), w.element, CustomWidget as unknown as Component<WidgetProps>, sandbox);
    return;
  }
  const url = widgetScript(w);
  if (url === null) throw new Error('widget_refused');
  if (r.getWidget(w.type)) return;
  await env.importScript(url);
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    await Promise.race([
      env.whenDefined(w.element),
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error('element not defined')), env.timeoutMs);
      })
    ]);
  } finally {
    clearTimeout(timer);
  }
  r.registerForeign(foreignSpec(w), w.element, CustomWidget as unknown as Component<WidgetProps>);
}

let loading: Promise<void> | null = null;

/** idle: not started (or the list failed), loading: scripts are being loaded, done. */
export type ForeignWidgetsState = 'idle' | 'loading' | 'done';
const state = writable<ForeignWidgetsState>('idle');
/** Whether foreign widgets are still loading: their types are then unknown but not broken. */
export const foreignWidgetsState: Readable<ForeignWidgetsState> = { subscribe: state.subscribe };

/**
 * Loads all foreign widgets once per page load. Widgets that fail are
 * skipped (logged); a failed list request is tried again on the next call.
 */
export function loadForeignWidgets(): Promise<void> {
  loading ??= (async () => {
    state.set('loading');
    let list: ForeignWidgetJSON[];
    try {
      list = (await request<{ widgets: ForeignWidgetJSON[] }>('GET', '/widgets')).widgets;
    } catch {
      loading = null;
      state.set('idle');
      return;
    }
    await Promise.all(
      list.map((w) =>
        loadForeignWidget(w).catch((e) => console.warn(`widget ${String(w?.type)} not loaded:`, e instanceof Error ? e.message : e))
      )
    );
    state.set('done');
  })();
  return loading;
}
