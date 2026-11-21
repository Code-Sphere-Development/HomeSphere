import type { WidgetProps } from './contract';

/**
 * The custom element adapter (Design §7): a foreign widget is a custom
 * element that gets the same inputs as a built-in widget, as properties
 * (config, bound, size, formFactor, readOnly, host). It reaches
 * capabilities only through `host`, the per-instance WidgetHost that
 * refuses everything not bound to the widget.
 */

/** The properties set on a foreign widget's element. */
export const WIDGET_PROPS = ['config', 'bound', 'size', 'formFactor', 'readOnly', 'host'] as const;

/** A valid custom element name (as the core checks it). */
export const ELEMENT_RE = /^[a-z][a-z0-9]*(-[a-z0-9]+)+$/;

export interface MountedWidget {
  /** Sets the properties that changed (by identity). */
  update(props: WidgetProps): void;
  /** Removes the element. */
  destroy(): void;
}

/**
 * Creates the element `element` (already defined) in target with the
 * widget's properties. Throws for an invalid or undefined element, so the
 * tile shows its error notice.
 */
export function mountCustomWidget(target: HTMLElement, element: string, props: WidgetProps): MountedWidget {
  if (!ELEMENT_RE.test(element) || !customElements.get(element)) throw new Error(`widget element ${element} not defined`);
  const el = document.createElement(element) as HTMLElement & Record<string, unknown>;
  const last = new Map<string, unknown>();
  const set = (p: WidgetProps) => {
    for (const key of WIDGET_PROPS) {
      const v = p[key];
      if (last.has(key) && last.get(key) === v) continue;
      last.set(key, v);
      el[key] = v;
    }
  };
  // Properties first: the element sees its inputs when it is connected.
  set(props);
  target.replaceChildren(el);
  return {
    update: set,
    destroy() {
      el.remove();
    }
  };
}
