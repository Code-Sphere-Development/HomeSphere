import type { SubWidget } from '$lib/dashboards';
import { currentState, type Capability, type Device } from '$lib/devices';
import type { CapState } from '$lib/ws';
import { aggregated } from '$lib/widgets/aggregate';
import type { BoundCapability } from '$lib/widgets/contract';
import { boundCapabilities } from '$lib/widgets/host';
import { getWidget, zoneOf, type RegisteredWidget } from '$lib/widgets/registry';
import { isVisible, visibleIfOf } from '$lib/visibility';

/** A chip that can be rendered: its registered widget and the capabilities it shows. */
export interface ResolvedChip {
  widget: SubWidget;
  entry: RegisteredWidget;
  bound: BoundCapability[];
}

/**
 * The widget and capabilities of a subheader chip for the viewer's devices;
 * null when it cannot be shown (unknown or non-info type, nothing bound the
 * viewer may see). Shared by the view and the editor's preview.
 */
export function resolveChip(widget: SubWidget, devices: Device[]): ResolvedChip | null {
  const entry = getWidget(widget.type);
  // Only info types belong here (grid widgets never render in the subheader).
  if (!entry || zoneOf(entry.spec) !== 'subheader') return null;
  const bound = entry.spec.binding === 'none' ? aggregated(widget, devices) : boundCapabilities(widget, devices);
  if (entry.spec.binding !== 'none' && bound.length === 0) return null;
  return { widget, entry, bound };
}

/** The capabilities the visibility conditions of the chips read. */
export function conditionIds(chips: { visible_if?: unknown }[]): string[] {
  return [...new Set(chips.map((c) => visibleIfOf(c)?.capability_id ?? '').filter(Boolean))];
}

/** Whether the chip's condition holds now (a chip without one: always). */
export function chipConditionOk(chip: { visible_if?: unknown }, caps: Map<string, Capability>, live: Map<string, CapState>): boolean {
  const c = visibleIfOf(chip);
  if (!c) return true;
  const cap = caps.get(c.capability_id);
  return isVisible(c, cap ? currentState(cap, live.get(cap.id)) : undefined);
}
