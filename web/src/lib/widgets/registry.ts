import type { Component } from 'svelte';
import { get } from 'svelte/store';
import { locale } from '$lib/i18n';
import type { Binding, Locale, Size, WidgetProps, WidgetSpec } from './contract';

export interface RegisteredWidget {
  spec: WidgetSpec;
  component: Component<WidgetProps>;
}

/** One entry of builtin-specs.json (shared with internal/dashboards/widgetspecs.go). */
export interface BuiltinSpecJSON {
  type: string;
  binding: string;
  display_types?: string[];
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
    ...(j.config_schema ? { configSchema: j.config_schema } : {})
  };
}

export function createRegistry() {
  const widgets = new Map<string, RegisteredWidget>();
  return {
    /** Registers (or replaces) a built-in widget type. */
    registerBuiltin(spec: WidgetSpec, component: Component<WidgetProps>): void {
      widgets.set(spec.type, { spec, component });
    },
    getWidget(type: string): RegisteredWidget | undefined {
      return widgets.get(type);
    },
    /**
     * The registered widgets sorted by title in the current language (then
     * type). displayType: only those that suit a capability of that display
     * type (capability widgets listing it, or listing none).
     */
    listWidgets(filter: { displayType?: string } = {}): RegisteredWidget[] {
      const l = get(locale);
      const dt = filter.displayType;
      return [...widgets.values()]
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
