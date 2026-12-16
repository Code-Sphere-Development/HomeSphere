<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { LayoutTab } from '$lib/dashboards';
  import { currentState, sendCommand, type Device } from '$lib/devices';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import { columns, compact, derive, fitRowHeight, measureChrome, minCells, MIN_TILE_REM, place, sectionCols, sectionRows, tabLayout, TILE_TYPES, widenNarrow, type LayoutV2, type PageChrome, type WidgetV2 } from '$lib/layout';
  import { createCapabilityWatcher } from '$lib/live';
  import { isVisible, visibleIfOf } from '$lib/visibility';
  import { states } from '$lib/ws';
  import '$lib/widgets/builtin';
  import type { BoundCapability } from '$lib/widgets/contract';
  import { configuredTypes, ofTypes } from '$lib/widgets/display-types';
  import { boundCapabilities } from '$lib/widgets/host';
  import { getWidget, widgetRevision, zoneOf, type RegisteredWidget } from '$lib/widgets/registry';
  import DetailsOverlay from './DetailsOverlay.svelte';
  import LightsOffButton from './LightsOffButton.svelte';
  import Section from './Section.svelte';
  import TileFrame from './TileFrame.svelte';

  /**
   * Renders the sections of one tab as the tile grid of the form factor (4/8/12
   * columns). Sections flow left to right by their width and wrap into
   * rows (top-aligned, each as high as its content). An inherited layout is reflowed from the grid it was made
   * for; in view mode the layout is compacted (unless `fillGaps` is off), so tiles the viewer may not
   * see leave no holes. Tiles are only rendered with what the viewer may see
   * (`devices`); live states are subscribed for exactly those capabilities.
   */
  let {
    tab,
    formFactor,
    inheritedFrom = null,
    devices,
    dashboardId,
    editing = false,
    fit = false,
    fillGaps = true,
    labelNoArea = true,
    controls = true,
    empty
  }: {
    /** The tab whose sections are shown (its subheader is the Subheader's). */
    tab: LayoutTab;
    formFactor: FormFactor;
    inheritedFrom?: FormFactor | null;
    devices: Device[];
    dashboardId: string;
    editing?: boolean;
    /** Fill the viewport height: the row height is derived from the number of rows (kiosk, layout.fit). */
    fit?: boolean;
    /** View mode moves tiles up into free space (compact); false keeps every tile where it is saved (dashboard setting fill_gaps). */
    fillGaps?: boolean;
    /** Untitled sections without an area are labelled "Ohne Raum" (false: dashboards not made of rooms, e.g. Aufgaben). */
    labelNoArea?: boolean;
    /** Buttons that send commands from a section heading ("Aus") are offered (false: kiosk). */
    controls?: boolean;
    /** Shown instead of the generic empty message when the tab has no sections. */
    empty?: Snippet;
  } = $props();

  /** Tiles of the tile family (TILE_TYPES) must not get narrower than this, whatever size the layout saved. */
  const minTileRem = MIN_TILE_REM;

  type Resolved = { entry: RegisteredWidget; bound: BoundCapability[] };

  const cols = $derived(columns(formFactor));

  /**
   * The widgets that can be shown: a registered type (a widget of a type not
   * known here that names a capability falls back to the plain tile; info
   * types belong to the subheader, never the grid) and, unless bound to
   * nothing, at least one capability the viewer may see.
   */
  const resolved = $derived.by(() => {
    void $widgetRevision; // foreign widgets register once their scripts are loaded (loader.ts)
    const m = new Map<string, Resolved>();
    for (const s of tab.sections) {
      for (const w of s.widgets) {
        let bound = boundCapabilities(w, devices);
        const entry = getWidget(w.type) ?? (w.capability_id && bound.length > 0 ? getWidget('tile') : undefined);
        // A device widget that lists display types (device_values) only gets the capabilities of those types: a device without any leaves no empty card.
        if (entry?.spec.binding === 'device' && entry.spec.displayTypes) bound = ofTypes(bound, configuredTypes(w.config, entry.spec.displayTypes));
        if (!entry || zoneOf(entry.spec) !== 'grid' || (entry.spec.binding !== 'none' && bound.length === 0)) continue;
        m.set(w.id, { entry, bound });
      }
    }
    return m;
  });

  // The section action "lights off": the lights of the section's widgets (not those shown read-only), their state and the command path.
  const boundById = $derived(new Map([...resolved.values()].flatMap((r) => r.bound.map((b) => [b.cap.id, b] as const))));
  function sectionLights(section: { widgets: WidgetV2[] }): BoundCapability[] {
    return section.widgets.flatMap((w) => (w.read_only ? [] : (resolved.get(w.id)?.bound ?? []))).filter((b) => b.cap.display_type === 'light');
  }
  function lightState(id: string) {
    const b = boundById.get(id);
    return b ? currentState(b.cap, $states.get(id)) : undefined;
  }
  /** A light of the page, one command (no confirmation, no PIN: planLightsOff leaves those out). */
  async function sendLight(id: string, name: string): Promise<void> {
    const b = boundById.get(id);
    if (!b || editing || b.cap.level !== 'control' || !(b.cap.commands ?? []).includes(name)) throw new Error('refused');
    if (b.cap.security_relevant || b.cap.require_pin || b.cap.type === 'lock') throw new Error('refused');
    await sendCommand(id, name);
  }

  // Conditional widgets (visible_if): the capabilities their conditions read are watched too.
  const capsById = $derived(new Map(devices.flatMap((d) => d.capabilities.map((c) => [c.id, c] as const))));
  const condIds = $derived([...new Set(tab.sections.flatMap((s) => s.widgets.map((w) => visibleIfOf(w)?.capability_id ?? '')).filter(Boolean))]);
  /** Whether the widget's condition holds now (always in edit mode: conditional widgets show dimmed there). */
  function conditionOk(w: WidgetV2): boolean {
    if (editing) return true;
    const c = visibleIfOf(w);
    if (!c) return true;
    const cap = capsById.get(c.capability_id);
    return isVisible(c, cap ? currentState(cap, $states.get(cap.id)) : undefined);
  }

  // The tile family has a minimum width (see `minTileRem`): measured from the grid, display only (the saved layout stays as it is).
  let cellPx = $state(0);
  let gapPx = $state(0);
  let remPx = $state(16);
  const minTileCells = $derived(minCells(minTileRem * remPx, cellPx, gapPx));

  const shown = $derived.by((): LayoutV2 => {
    const from = inheritedFrom && inheritedFrom !== formFactor ? columns(inheritedFrom) : cols;
    let l: LayoutV2 = tabLayout(
      fit,
      tab.sections.map((s) => ({
        ...s,
        widgets: s.widgets.filter((w) => resolved.has(w.id)).map((w) => (from === cols ? { ...w, w: Math.min(w.w, sectionCols(s, cols)) } : w))
      }))
    );
    l = from !== cols ? derive(l, from, cols, (type) => getWidget(type)?.spec.sizes) : place(l, cols);
    if (!editing) {
      l = widenNarrow(l, cols, minTileCells, TILE_TYPES);
      // A derived layout is already flowed in reading order; compacting it would pull tiles across the column groups again.
      if (fillGaps && from === cols) l = compact(l, cols);
      // Conditional widgets that are hidden now leave their cells empty: they are only dropped after compacting.
      l = { ...l, sections: l.sections.map((s) => ({ ...s, widgets: s.widgets.filter(conditionOk) })).filter((s) => s.widgets.length > 0) };
    }
    return l;
  });

  // fit: tile rows over the rows of sections (sections side by side share
  // a row; the tallest counts), so the row height can be (viewport - chrome) / rows.
  const sectionRowList = $derived(sectionRows(shown.sections, cols));
  const rowCount = $derived(
    sectionRowList.reduce(
      (n, row) => n + Math.max(0, ...row.map((s) => s.widgets.reduce((m, w) => Math.max(m, (w.y ?? 0) + w.h), 0))),
      0
    )
  );
  // The real chrome around the grid (title, tab bar, subheader, page padding:
  // whatever stands above it), measured, not assumed. Re-measured when the
  // window or the page content changes size (chips wrapping onto a second
  // row, a tab bar appearing); the grid's own height does not move its top.
  let sectionsEl = $state<HTMLElement>();
  let chrome = $state<PageChrome>({ top: 0, bottom: 0 });
  $effect(() => {
    if (!fit || !sectionsEl) return;
    const el = sectionsEl;
    let last = { top: -1, bottom: -1 };
    const measure = () => {
      const next = measureChrome(el);
      if (next.top === last.top && next.bottom === last.bottom) return;
      last = next;
      chrome = next;
    };
    measure();
    window.addEventListener('resize', measure);
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
    if (el.parentElement) ro?.observe(el.parentElement);
    return () => {
      window.removeEventListener('resize', measure);
      ro?.disconnect();
    };
  });
  // Cell width, gap and rem in px: the grid is cols equal columns with gaps, and the minimum width of a tile is turned into cells.
  $effect(() => {
    if (!sectionsEl) return;
    const el = sectionsEl;
    const measure = () => {
      const cs = getComputedStyle(el);
      const gap = parseFloat(cs.columnGap) || 0;
      gapPx = gap;
      remPx = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      cellPx = el.clientWidth > 0 ? (el.clientWidth - gap * (cols - 1)) / cols : 0;
    };
    measure();
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
    ro?.observe(el);
    return () => ro?.disconnect();
  });
  const fitRow = $derived(fit ? fitRowHeight(rowCount, sectionRowList.length, chrome) : undefined);

  const placed = (w: WidgetV2): w is WidgetV2 & { x: number; y: number } => w.x !== undefined && w.y !== undefined;

  // Live updates for the capabilities on screen (every shown widget, also in folded sections:
  // a subscription brings no current state, so it must already run when a section unfolds).
  const ids = $derived([...new Set([...resolved.values()].flatMap((r) => r.bound.map((b) => b.cap.id)).concat(condIds))]);
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(ids));
  $effect(() => () => watcher.stop());

  // Folded sections, remembered per dashboard on this device.
  const storageKey = $derived(`smarthome.dashboard.collapsed.${dashboardId}`);
  let collapsed = $state<string[]>([]);
  $effect(() => {
    collapsed = readCollapsed(storageKey);
  });

  function readCollapsed(key: string): string[] {
    try {
      const v = JSON.parse(localStorage.getItem(key) ?? '[]');
      return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : [];
    } catch {
      return [];
    }
  }

  function toggle(sectionId: string) {
    collapsed = collapsed.includes(sectionId) ? collapsed.filter((id) => id !== sectionId) : [...collapsed, sectionId];
    try {
      localStorage.setItem(storageKey, JSON.stringify(collapsed));
    } catch {
      // storage full or disabled: folding still works for this visit
    }
  }

  // The details overlay: only for a capability one of the widgets is bound to.
  let details = $state<{ capId: string; readOnly: boolean } | null>(null);
  // The options of a desk widget (its picked capabilities and position names) also apply in its details dialog.
  const detailsConfig = $derived.by(() => {
    if (!details) return undefined;
    for (const s of tab.sections) {
      for (const w of s.widgets) {
        if (w.type === 'desk' && resolved.get(w.id)?.bound.some((x) => x.cap.id === details!.capId)) return w.config;
      }
    }
    return undefined;
  });
  const detailsRef = $derived.by(() => {
    if (!details) return undefined;
    for (const r of resolved.values()) {
      const b = r.bound.find((x) => x.cap.id === details!.capId);
      if (b) return b;
    }
    return undefined;
  });
</script>

{#if shown.sections.length === 0}
  {#if empty}{@render empty()}{:else}<p class="meta">{t('dashboard.empty')}</p>{/if}
{/if}
<div class="sections" bind:this={sectionsEl} style:--tile-row={fitRow} style:--dash-cols={cols}>
{#each shown.sections as section (section.id)}
  {@const title = section.title || (labelNoArea && section.area_id === '' && shown.sections.length > 1 ? t('dashboard.no_area') : '')}
  {#snippet lightsOff()}
    <LightsOffButton
      bound={sectionLights(section)}
      stateOf={lightState}
      send={sendLight}
      label={t('dashboard.lights_off.room')}
      ariaLabel={t('dashboard.lights_off.room_aria', { room: title })}
      disabled={editing}
    />
  {/snippet}
  <Section
    id={section.id}
    {title}
    cols={sectionCols(section, cols)}
    collapsible={section.collapsible}
    collapsed={section.collapsible && !!title && collapsed.includes(section.id)}
    ontoggle={() => toggle(section.id)}
    room={section.area_id && section.title ? { areaId: section.area_id, title: section.title } : null}
    action={controls && section.action === 'lights_off' && sectionLights(section).some((b) => b.cap.level === 'control') ? lightsOff : undefined}
  >
    {#each section.widgets.filter(placed) as w (w.id)}
      {@const r = resolved.get(w.id)}
      {#if r}
        <TileFrame
          widget={w}
          entry={r.entry}
          bound={r.bound}
          {formFactor}
          onDetails={(capId, readOnly) => (details = { capId, readOnly })}
        />
      {/if}
    {/each}
  </Section>
{/each}
</div>

{#if details && detailsRef}
  <DetailsOverlay
    cap={detailsRef.cap}
    device={detailsRef.device}
    readOnly={details.readOnly}
    widgetConfig={detailsConfig}
    onclose={() => (details = null)}
  />
{/if}

<style>
  /* Sections on the dashboard's columns: side by side by their width, wrapping into rows. */
  .sections {
    display: grid;
    grid-template-columns: repeat(var(--dash-cols), minmax(0, 1fr));
    column-gap: var(--tile-gap);
    row-gap: var(--space-4);
    align-items: start;
  }
</style>
