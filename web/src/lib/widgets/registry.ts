import type { Component } from 'svelte';
import { get, writable, type Readable } from 'svelte/store';
import { locale } from '$lib/i18n';
import type { Binding, Locale, Size, WidgetProps, WidgetSpec } from './contract';

export interface RegisteredWidget {
  spec: WidgetSpec;
  component: Component<WidgetProps>;
  /** Foreign widgets: the custom element rendered by CustomWidget (adapter.ts) in place of component. */
  element?: string;
  /** Foreign widgets that run in the sandbox frame (spec 10.1): rendered by SandboxFrame. */
  sandbox?: SandboxedWidget;
}

/** Where a sandboxed widget comes from: what its frame token is asked for. */
export interface SandboxedWidget {
  /** "plugin:<id>" or "package:<id>". */
  origin: string;
  /** Its module, relative to the origin's assets. */
  script: string;
  widgetType: string;
}

/** One entry of builtin-specs.json (shared with internal/dashboards/widgetspecs.go). */
export interface BuiltinSpecJSON {
  type: string;
  binding: string;
  display_types?: string[];
  /** "subheader" for info types (only allowed in a tab's subheader); absent: the grid. */
  zone?: string;
  sizes: { min: Size; max: Size; default: Record<string, Size> };
  config_schema?: object;
}

/** A WidgetSpec from its builtin-specs.json entry plus title and icon (not part of the shared file). */
export function specFromJSON(j: BuiltinSpecJSON, title: Record<Locale, string>, icon: string): WidgetSpec {
  const d = j.sizes.default;
  return {
    type: j.type,
    title,
    icon,
    binding: j.binding as Binding,
    sizes: { min: j.sizes.min, max: j.sizes.max, default: { phone: d.phone, tablet: d.tablet, desktop: d.desktop } },
    ...(j.display_types ? { displayTypes: j.display_types } : {}),
    ...(j.zone === 'subheader' ? { zone: 'subheader' as const } : {}),
    ...(j.config_schema ? { configSchema: j.config_schema } : {})
  };
}

/** Where a widget type may stand: the grid of a section or a tab's subheader. */
export type WidgetZone = 'grid' | 'subheader';

/** The zone of a widget type (absent in the spec: the grid). */
export function zoneOf(spec: WidgetSpec): WidgetZone {
  return spec.zone === 'subheader' ? 'subheader' : 'grid';
}

export function createRegistry() {
  const widgets = new Map<string, RegisteredWidget>();
  /** Counts registrations: foreign widgets arrive after the page has rendered. */
  const revision = writable(0);
  return {
    /** Changes whenever a widget type is registered (read it to recompute with new types). */
    revision: { subscribe: revision.subscribe } as Readable<number>,
    /** Registers (or replaces) a built-in widget type. */
    registerBuiltin(spec: WidgetSpec, component: Component<WidgetProps>): void {
      widgets.set(spec.type, { spec, component });
      revision.update((n) => n + 1);
    },
    /**
     * Registers a foreign widget type rendered by a custom element (plugin
     * widgets, widget packages). It never replaces a built-in or an already
     * registered type; returns whether it was registered. sandbox: it runs
     * in the sandbox frame.
     */
    registerForeign(spec: WidgetSpec, element: string, component: Component<WidgetProps>, sandbox?: SandboxedWidget): boolean {
      if (widgets.has(spec.type)) return false;
      widgets.set(spec.type, { spec, component, element, ...(sandbox ? { sandbox } : {}) });
      revision.update((n) => n + 1);
      return true;
    },
    getWidget(type: string): RegisteredWidget | undefined {
      return widgets.get(type);
    },
    /**
     * The registered widgets of a zone (default: the grid; info types are
     * only listed for zone "subheader") sorted by title in the current
     * language (then type). displayType: only those that suit a capability
     * of that display type (capability widgets listing it, or listing none).
     */
    listWidgets(filter: { displayType?: string; zone?: WidgetZone } = {}): RegisteredWidget[] {
      const l = get(locale);
      const dt = filter.displayType;
      const zone = filter.zone ?? 'grid';
      return [...widgets.values()]
        .filter(({ spec }) => zoneOf(spec) === zone)
        .filter(
          ({ spec }) =>
            dt === undefined || (spec.binding === 'capability' && (!spec.displayTypes || spec.displayTypes.includes(dt)))
        )
        .sort((a, b) => a.spec.title[l].localeCompare(b.spec.title[l], l) || a.spec.type.localeCompare(b.spec.type));
    }
  };
}

export type Registry = ReturnType<typeof createRegistry>;

/** The registry of the app (built-ins: $lib/widgets/builtin). */
export const registry = createRegistry();
export const registerBuiltin = registry.registerBuiltin;
export const getWidget = registry.getWidget;
export const listWidgets = registry.listWidgets;
/** Changes when a widget type is registered (see Registry.revision). */
export const widgetRevision = registry.revision;
