<script lang="ts">
  import { mdiArrowDown, mdiArrowLeft, mdiArrowRight, mdiArrowUp, mdiCog, mdiDelete, mdiDrag, mdiPencil, mdiPlus } from '@mdi/js';
  import { onDestroy, onMount, tick } from 'svelte';
  import { beforeNavigate, goto } from '$app/navigation';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors } from '$lib/admin/types';
  import type { Dashboard } from '$lib/dashboards';
  import type { Area, Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import type { FormFactor } from '$lib/formfactor';
  import { sortAreas, type Floor } from '$lib/floors';
  import { locale, t } from '$lib/i18n';
  import { columns, measureChrome, move, moveToSectionAt, place, resize, sectionCols, setSectionWidth, type LayoutV2, type SubWidgetV3, type WidgetV2 } from '$lib/layout';
  import { createCapabilityWatcher } from '$lib/live';
  import '$lib/widgets/builtin';
  import { boundCapabilities } from '$lib/widgets/host';
  import { foreignWidgetsState } from '$lib/widgets/loader';
  import { visibleIfOf } from '$lib/visibility';
  import { states } from '$lib/ws';
  import type { SubWidget } from '$lib/dashboards';
  import ChipFrame from '../dashboard/ChipFrame.svelte';
  import { chipConditionOk, conditionIds, resolveChip } from '../dashboard/chips';
  import { getWidget, listWidgets, widgetRevision } from '$lib/widgets/registry';
  import ConfirmHost from '../admin/ConfirmHost.svelte';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import WidgetSettings, { type WidgetSettingsChange } from './WidgetSettings.svelte';
  import { createAutoScroll } from './autoscroll';
  import { previewMove, previewResize, pushedIds, rectOf, rowCount } from './grid';
  import { EditorDrafts } from './drafts.svelte';
  import EditTile from './EditTile.svelte';
  import {
    addSection,
    addWidget,
    brokenReason,
    contentHeight,
    defaultSize,
    duplicateWidget,
    findWidget,
    initialConfig,
    keyEdit,
    limitsOf,
    MAX_CHIPS,
    MAX_TAB_TITLE,
    MAX_TABS,
    moveChip,
    moveSection,
    moveToSection,
    newChipId,
    newId,
    removeSection,
    removeWidget,
    renameSection,
    reorderChip,
    reorderSection,
    updateWidget,
    viewChrome,
    widthChoices
  } from './ops';
  import AddWidget from './AddWidget.svelte';
  import ChipPalette from './ChipPalette.svelte';
  import TileTools from './TileTools.svelte';
  import Toolbar from './Toolbar.svelte';
  import type { Draft } from './adder';
  import { paletteEntries, type PaletteEntry } from './palette';
  import { displayName } from '$lib/text';

  /**
   * Edit mode of a dashboard (admins only), shown in place of the grid.
   * Layouts are edited per form factor in memory (EditorDrafts) and saved
   * together; the preview shows the grid of the chosen form factor in its
   * width with the true positions (never compacted). Leaving with unsaved
   * changes asks first (in-app navigation and closing the tab).
   *
   * One tab is edited at a time: its subheader (info chips, reordered with
   * buttons, settings in the modal) and its sections. The tab bar adds,
   * renames, moves and deletes tabs for every form factor at once.
   */
  let {
    dashboard,
    devices,
    formFactor,
    tab = '',
    onclose
  }: {
    dashboard: Dashboard;
    devices: Device[];
    /** The form factor to start with (the one of this screen). */
    formFactor: FormFactor;
    /** The tab to start with (the one shown; "" or unknown: the first). */
    tab?: string;
    /** Edit mode ends; `saved`: something was stored (the view reloads). */
    /** `tabId`: the tab being edited, when it is stored (not when unsaved changes were discarded). */
    onclose: (saved: boolean, tabId?: string) => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  const drafts = new EditorDrafts(dashboard.id, dashboard.slug, tab);
  const confirmer = new Confirmer();
  const template = $derived(dashboard.template !== null);
  const helpId = `edit-help-${Math.random().toString(36).slice(2)}`;
  /** Preview width per form factor (desktop: the full width). */
  const WIDTH: Record<FormFactor, string> = { phone: '26rem', tablet: '48rem', desktop: 'none' };

  let areas = $state<Area[]>([]);
  let areasKnown = $state(false);
  let floors = $state<Floor[]>([]);
  let selectedId = $state<string | null>(null);
  let configOpen = $state(false);
  let paletteOpen = $state(false);
  /** What the palette adds to: a section (widgets) or the subheader (info chips). */
  let paletteZone = $state<'grid' | 'subheader'>('grid');
  let chipConfigId = $state<string | null>(null);
  /** The chip whose toolbar is open (a tile and a chip are never selected together). */
  let selectedChipId = $state<string | null>(null);
  /** The tab title dialog: a new tab, or renaming tab `id`. */
  let tabDialog = $state<{ id: string | null; title: string } | null>(null);
  let announce = $state('');
  let notice = $state('');
  let error = $state('');
  let leaving = false;
  let canvas = $state<HTMLDivElement>();
  let probeRow = $state<HTMLDivElement>();
  let probeGap = $state<HTMLDivElement>();
  let probeHeading = $state<HTMLDivElement>();
  let probeTabBar = $state<HTMLDivElement>();
  let probeSubheader = $state<HTMLDivElement>();
  // Marks the editor's top: what stands above it (title, page padding) also stands above the grid in view mode.
  let topMark = $state<HTMLDivElement>();

  onMount(() => {
    // svelte-ignore state_referenced_locally
    if (!template) void drafts.select(formFactor);
    // The rooms of the palette in the order of the core: by floor (level), then name.
    listAreasWithFloors()
      .then((r) => {
        areas = sortAreas(r.areas, r.floors);
        floors = r.floors;
        areasKnown = true;
      })
      .catch(() => (areasKnown = false));
  });

  const cols = $derived(columns(drafts.ff));
  const layout = $derived(drafts.layout ? place(drafts.layout, cols) : undefined);
  const editable = $derived(drafts.editable && !template);
  const areaIds = $derived(areasKnown ? new Set(areas.map((a) => a.id)) : null);

  type Info = {
    title: string;
    target: string;
    entry: ReturnType<typeof getWidget>;
    bound: ReturnType<typeof boundCapabilities>;
    broken: ReturnType<typeof brokenReason>;
  };

  const infos = $derived.by(() => {
    void $widgetRevision; // foreign widgets arrive later
    const m = new Map<string, Info>();
    if (!layout) return m;
    for (const s of layout.sections) for (const w of s.widgets) m.set(w.id, describe(w));
    return m;
  });

  function describe(w: WidgetV2): Info {
    const entry = getWidget(w.type);
    const bound = boundCapabilities(w, devices);
    const broken = brokenReason(w, entry?.spec, devices, areaIds, $foreignWidgetsState === 'loading');
    const typeTitle = entry?.spec.title[$locale] ?? w.type;
    let target = '';
    if (w.capability_id) {
      const b = bound.find((x) => x.cap.id === w.capability_id);
      target = b ? (b.cap.name ? `${displayName(b.device.name)}: ${b.cap.name}` : displayName(b.device.name)) : '';
    } else if (w.device_id) {
      target = devices.find((d) => d.id === w.device_id)?.name ?? '';
    } else if (w.area_id) {
      target = areas.find((a) => a.id === w.area_id)?.name ?? '';
    }
    return { title: target ? `${typeTitle}: ${target}` : typeTitle, target, entry, bound, broken };
  }

  // Live states for the previews.
  const capsById = $derived(new Map(devices.flatMap((d) => d.capabilities.map((c) => [c.id, c] as const))));
  // The info chips are previews too: their values and the capabilities their conditions read.
  const chipCaps = $derived(drafts.subheader.flatMap((c) => resolveChip(c as SubWidget, devices)?.bound.map((b) => b.cap.id) ?? []));
  const capIds = $derived([...new Set([...[...infos.values()].flatMap((i) => i.bound.map((b) => b.cap.id)), ...chipCaps, ...conditionIds(drafts.subheader)])]);
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(capIds));
  $effect(() => () => watcher.stop());

  const selected = $derived(selectedId && layout ? findWidget(layout, selectedId) : undefined);

  // --- live preview while a tile is dragged or resized -----------------------
  // The layout as it would be if the tile were dropped now (the tiles in the
  // way pushed down); the tile itself follows the pointer where it is.
  let preview = $state.raw<LayoutV2 | null>(null);
  let dragId = $state<string | null>(null);
  let dragMode = $state<'move' | 'resize'>('move');
  const shown = $derived(preview ?? layout);
  const shownRects = $derived.by(() => {
    const m = new Map<string, WidgetV2 & { x: number; y: number }>();
    for (const s of shown?.sections ?? []) for (const w of s.widgets) if (w.x !== undefined && w.y !== undefined) m.set(w.id, w as WidgetV2 & { x: number; y: number });
    return m;
  });
  const placeholder = $derived(preview && dragId ? rectOf(preview, dragId) : undefined);
  const pushed = $derived(preview && layout && dragId ? pushedIds(layout, preview, dragId) : new Set<string>());
  /** The tile as shown now: pushed aside in the preview; the one being moved stays where it was (it floats). */
  function shownTile(w: WidgetV2 & { x: number; y: number }) {
    return dragId === w.id && dragMode === 'move' ? w : (shownRects.get(w.id) ?? w);
  }

  function previewDrag(w: WidgetV2, target: { sectionId: string; x: number; y: number } | null) {
    if (!layout || !target) {
      preview = null;
      dragId = null;
      return;
    }
    dragMode = 'move';
    dragId = w.id;
    preview = previewMove(layout, w.id, target, cols);
  }

  function previewSize(w: WidgetV2, size: { w: number; h: number } | null) {
    if (!layout || !size) {
      if (dragMode === 'resize') {
        preview = null;
        dragId = null;
      }
      return;
    }
    dragMode = 'resize';
    dragId = w.id;
    preview = previewResize(layout, w.id, size.w, size.h, cols, limitsOf(infos.get(w.id)?.entry?.spec));
  }
  const sectionChoices = $derived(layout?.sections.map((s) => ({ id: s.id, title: s.title, area_id: s.area_id })) ?? []);

  function say(text: string) {
    // Re-set so the same message is announced again.
    announce = '';
    void tick().then(() => (announce = text));
  }

  function apply(next: LayoutV2) {
    drafts.apply(next);
    notice = '';
  }

  // --- tiles -------------------------------------------------------------

  function focusTile(id: string) {
    void tick().then(() => canvas?.querySelector<HTMLElement>(`[data-edit-tile="${CSS.escape(id)}"]`)?.focus());
  }

  function placedOf(l: LayoutV2, id: string) {
    return findWidget(place(l, cols), id)?.widget;
  }

  function onTileKey(e: KeyboardEvent, w: WidgetV2) {
    if (!editable || !layout) return;
    const info = infos.get(w.id);
    const title = info?.title ?? w.type;
    if (e.key === 'Delete' || e.key === 'Backspace') {
      e.preventDefault();
      remove(w.id);
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      selectedId = w.id;
      configOpen = true;
      return;
    }
    const next = keyEdit(layout, w.id, e.key, e.shiftKey, cols, limitsOf(info?.entry?.spec));
    if (!next) return;
    e.preventDefault();
    apply(next);
    const n = placedOf(next, w.id);
    if (!n) return;
    say(
      e.shiftKey
        ? t('editor.announce.resized', { title, w: n.w, h: n.h })
        : t('editor.announce.moved', { title, x: (n.x ?? 0) + 1, y: (n.y ?? 0) + 1 })
    );
  }

  function moveTo(w: WidgetV2, x: number, y: number) {
    if (!layout) return;
    const next = move(layout, w.id, x, y, cols);
    apply(next);
    const n = placedOf(next, w.id);
    if (n) say(t('editor.announce.moved', { title: infos.get(w.id)?.title ?? w.type, x: (n.x ?? 0) + 1, y: (n.y ?? 0) + 1 }));
  }

  /** Dropped on another section's grid: one edit (one undo step), narrowed to the section if needed. */
  function moveAcross(w: WidgetV2, sectionId: string, x: number, y: number) {
    if (!layout) return;
    const next = moveToSectionAt(layout, w.id, sectionId, x, y, cols);
    if (next === layout) return;
    apply(next);
    const target = next.sections.find((s) => s.id === sectionId);
    say(t('editor.announce.moved_section', { title: infos.get(w.id)?.title ?? w.type, section: target?.title || t('editor.section_untitled') }));
    focusTile(w.id);
  }

  function resizeTo(w: WidgetV2, nw: number, nh: number) {
    if (!layout) return;
    const next = resize(layout, w.id, nw, nh, cols, limitsOf(infos.get(w.id)?.entry?.spec));
    apply(next);
    const n = placedOf(next, w.id);
    if (n) say(t('editor.announce.resized', { title: infos.get(w.id)?.title ?? w.type, w: n.w, h: n.h }));
  }

  function duplicate(w: WidgetV2) {
    if (!layout) return;
    const id = newId(layout, 'w', drafts.usedIds);
    apply(duplicateWidget(layout, w.id, id, cols));
    selectedId = id;
    say(t('editor.announce.duplicated', { title: infos.get(w.id)?.title ?? w.type }));
    focusTile(id);
  }

  function remove(id: string) {
    if (!layout) return;
    const title = infos.get(id)?.title ?? id;
    const section = findWidget(layout, id)?.section;
    const rest = section?.widgets.filter((w) => w.id !== id) ?? [];
    apply(removeWidget(layout, id));
    if (selectedId === id) {
      selectedId = null;
      configOpen = false;
    }
    say(t('editor.announce.removed_undo', { title }));
    if (rest.length > 0) focusTile(rest[0].id);
  }

  // --- widget settings (modal) ---------------------------------------------

  function typeChoicesFor(w: WidgetV2) {
    const spec = getWidget(w.type)?.spec;
    if (!spec || spec.binding !== 'capability') return spec ? [getWidget(w.type)!] : [];
    const dt = infos.get(w.id)?.bound.find((b) => b.cap.id === w.capability_id)?.cap.display_type;
    return dt ? listWidgets({ displayType: dt }) : [getWidget(w.type)!];
  }

  /** The settings dialog's changes as one edit (one undo step): type, settings, section. */
  function applySettings(w: WidgetV2, fromSection: string, change: WidgetSettingsChange) {
    if (!layout) return;
    let next = layout;
    const entry = getWidget(change.type);
    if (change.type !== w.type && entry) {
      // A new type starts with its own settings and is clamped to its sizes.
      next = updateWidget(next, w.id, (cur) => {
        const c = { ...cur, type: change.type };
        delete c.config;
        return c;
      });
      next = resize(next, w.id, w.w, w.h, cols, entry.spec.sizes);
    }
    if (change.config) next = updateWidget(next, w.id, (cur) => ({ ...cur, config: change.config }));
    if (change.visibleIf !== undefined) {
      const cond = change.visibleIf;
      next = updateWidget(next, w.id, (cur) => {
        const c = { ...cur };
        if (cond) c.visible_if = cond;
        else delete c.visible_if;
        return c;
      });
    }
    if (change.sectionId !== fromSection) next = moveToSection(next, w.id, change.sectionId, cols);
    if (next !== layout) apply(next);
    closeSettings(w.id);
  }

  function closeSettings(id: string) {
    configOpen = false;
    focusTile(id);
  }

  // --- sections ------------------------------------------------------------

  function newSection() {
    if (!layout) return;
    const r = addSection(layout, '', drafts.usedIds);
    apply(r.layout);
    void tick().then(() => canvas?.querySelector<HTMLInputElement>(`[data-section-title="${CSS.escape(r.id)}"]`)?.focus());
  }

  function deleteSection(id: string, title: string, count: number) {
    const run = () => {
      if (layout) apply(removeSection(layout, id));
    };
    if (count === 0) run();
    else confirmer.ask(t('editor.section_delete_confirm', { title: title || t('editor.section_untitled'), count }), run, t('editor.section_delete', { title: title || t('editor.section_untitled') }));
  }

  // Width: whole columns of the form factor's grid; widgets that no longer fit are narrowed or moved.
  const widths = $derived(widthChoices(cols));
  const widthLabel = (w: number) =>
    w === 0
      ? t('editor.width_full')
      : t(w === 1 ? 'editor.width_col' : 'editor.width_cols', { part: widths.find((c) => c.w === w)?.label ?? `${w}/${cols}`, n: w });

  function setWidth(id: string, w: number) {
    if (layout) apply(setSectionWidth(layout, id, w, cols));
  }

  // Reordering sections by dragging the handle (Pointer Events, so touch works
  // too); the ↑/↓ buttons stay for the keyboard. The drop side is the half of
  // the target the pointer is in: for a section spanning the whole row its
  // upper half; for sections side by side the half along the diagonal
  // (top/left = before). Near the top/bottom edge the page scrolls.
  const sectionScroll = createAutoScroll();
  // Leaving edit mode mid-drag must not leave the page scrolling.
  onDestroy(() => sectionScroll.stop());
  let sectionDrag = $state<{ id: string; pointer: number; over: string | null; before: boolean } | null>(null);

  function sectionDragStart(e: PointerEvent, id: string) {
    if (!editable || e.button !== 0) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
    sectionDrag = { id, pointer: e.pointerId, over: null, before: true };
  }

  function sectionDragMove(e: PointerEvent) {
    if (!sectionDrag || e.pointerId !== sectionDrag.pointer) return;
    sectionScroll.update(e.clientY);
    const el = document.elementFromPoint?.(e.clientX, e.clientY)?.closest<HTMLElement>('[data-esection]');
    const id = el?.dataset.esection;
    if (!el || !id || id === sectionDrag.id) {
      sectionDrag = { ...sectionDrag, over: null };
      return;
    }
    const r = el.getBoundingClientRect();
    const fx = (e.clientX - r.left) / (r.width || 1);
    const fy = (e.clientY - r.top) / (r.height || 1);
    const before = Number(el.dataset.span) >= cols ? fy < 0.5 : fx + fy < 1;
    sectionDrag = { ...sectionDrag, over: id, before };
  }

  function sectionDragEnd(e: PointerEvent) {
    if (!sectionDrag || e.pointerId !== sectionDrag.pointer) return;
    sectionScroll.stop();
    const { id, over, before } = sectionDrag;
    sectionDrag = null;
    if (!layout || !over) return;
    const next = reorderSection(layout, id, over, before);
    if (next === layout) return;
    apply(next);
    const s = next.sections.find((x) => x.id === id);
    say(t('editor.announce.section_moved', { title: s?.title || t('editor.section_untitled'), n: next.sections.indexOf(s!) + 1 }));
  }

  // --- palette -------------------------------------------------------------

  const subheaderTypes = (f: { displayType?: string } = {}) => listWidgets({ ...f, zone: 'subheader' });
  // The info chips have their own, smaller dialog (no section, size or shape); widgets use AddWidget.
  const chipEntries = $derived.by(() => {
    void $widgetRevision; // foreign widgets arrive later
    if (!paletteOpen || paletteZone !== 'subheader') return [];
    return paletteEntries(devices, areas, subheaderTypes);
  });
  /** The dashboard's background as CSS, for the canvas of the preview (an image background: the page colour). */
  const previewBackground = $derived(dashboard.background?.kind === 'preset' ? `var(--dash-bg-${dashboard.background.preset})` : '');

  function openPalette(zone: 'grid' | 'subheader') {
    paletteZone = zone;
    paletteOpen = true;
  }
  const paletteSection = $derived(selected?.section.id ?? layout?.sections.at(-1)?.id ?? '');

  /**
   * Adds the widget the dialog composed to the section (a new one for ""),
   * as one undo step. `keepOpen` ("Hinzufügen und weiter"): the dialog stays,
   * the tile is not selected. Returns the section it went into.
   */
  function add(draft: Draft, label: string, sectionId: string, keepOpen: boolean): string | undefined {
    const reg = getWidget(draft.type);
    if (!layout || !reg) return undefined;
    let l: LayoutV2 = layout;
    let sid = l.sections.some((s) => s.id === sectionId) ? sectionId : '';
    if (!sid) {
      const r = addSection(l, '', drafts.usedIds);
      l = r.layout;
      sid = r.id;
    }
    const id = newId(l, 'w', drafts.usedIds);
    const w: WidgetV2 = { id, type: draft.type, w: draft.w, h: draft.h, ...draft.ref, ...(draft.config ? { config: draft.config } : {}) };
    apply(addWidget(l, sid, w, cols));
    say(t('editor.announce.added', { title: label }));
    if (keepOpen) return sid;
    paletteOpen = false;
    selectedId = id;
    // A widget that is bound to nothing and has settings opens them right away (text, lists); a bound one is done.
    const props = (reg.spec.configSchema as { properties?: object } | undefined)?.properties;
    if (reg.spec.binding === 'none' && props && Object.keys(props).length > 0) configOpen = true;
    else focusTile(id);
    return sid;
  }

  // --- subheader (info chips) ----------------------------------------------

  const chips = $derived(drafts.subheader);
  /** Chip types that count or average over the devices of a room (optional). */
  const ROOM_TYPES = new Set(['info_count', 'info_average']);

  function chipTitle(c: SubWidgetV3): string {
    const typeTitle = getWidget(c.type)?.spec.title[$locale] ?? c.type;
    const parts: string[] = [];
    if (c.capability_id) {
      const b = boundCapabilities(c as WidgetV2, devices).find((x) => x.cap.id === c.capability_id);
      if (b) parts.push(b.cap.name ? `${displayName(b.device.name)}: ${b.cap.name}` : displayName(b.device.name));
    }
    const dt = (c.config as { display_type?: unknown } | undefined)?.display_type;
    if (typeof dt === 'string') {
      const key = `widgets.info.${c.type === 'info_average' ? 'average' : 'count'}.${dt}`;
      const label = t(key);
      parts.push(label === key ? dt : label);
    }
    const room = c.area_id ? areas.find((a) => a.id === c.area_id)?.name : '';
    const what = parts.length > 0 ? `${typeTitle}: ${parts.join(' ')}` : typeTitle;
    return room ? `${what} (${room})` : what;
  }

  const chipBroken = (c: SubWidgetV3) =>
    brokenReason(c as WidgetV2, getWidget(c.type)?.spec, devices, areaIds, $foreignWidgetsState === 'loading');

  function addChip(entry: PaletteEntry, type: string) {
    const reg = getWidget(type);
    if (!layout || !reg || chips.length >= MAX_CHIPS) return;
    const id = newChipId(layout, chips, drafts.usedIds);
    const config = initialConfig(reg.spec.configSchema);
    drafts.applySubheader([...chips, { id, type, ...entry.ref, ...(config ? { config } : {}) }]);
    notice = '';
    paletteOpen = false;
    say(t('editor.announce.added', { title: entry.label }));
    // A count or average starts with the first display type: the settings show which.
    if (config) chipConfigId = id;
  }

  /**
   * After a move the pressed button keeps the focus; at either end it is
   * disabled, so the focus goes to the other direction's button (keyboard
   * users are not dropped to the page).
   */
  function refocusMove(scope: string, dir: number) {
    void tick().then(() => {
      const at = (d: number) => document.querySelector<HTMLButtonElement>(`${scope} [data-move="${d}"]`);
      const el = at(dir);
      (el && !el.disabled ? el : at(-dir))?.focus();
    });
  }

  function moveChipBy(c: SubWidgetV3, delta: number) {
    const next = moveChip(chips, c.id, delta);
    if (next === chips) return;
    drafts.applySubheader(next);
    notice = '';
    say(t('editor.announce.chip_moved', { title: chipTitle(c), n: next.indexOf(c) + 1, total: next.length }));
    refocusMove(`[data-chip="${CSS.escape(c.id)}"]`, delta);
  }

  // Reordering the chips by dragging them (pointer events with capture: mouse and touch; the
  // arrow buttons and Alt/Ctrl + arrow keys stay for the keyboard). Info chips only live in the
  // subheader and grid tiles only in sections, so a drag never crosses between the zones.
  // A short tap does not drag: the mouse needs DRAG_PX of movement, a finger a short hold
  // (moving before that is the page scrolling).
  const DRAG_PX = 6;
  const HOLD_MS = 350;
  type ChipDrag = { id: string; pointer: number; touch: boolean; sx: number; sy: number; active: boolean; over: string | null; before: boolean };
  let chipDrag = $state<ChipDrag | null>(null);
  /** A drag just ended: the click that follows it must not select the chip. */
  let chipClickBlocked = false;
  let holdTimer: ReturnType<typeof setTimeout> | undefined;
  const chipScroll = createAutoScroll();
  onDestroy(() => {
    chipScroll.stop();
    clearTimeout(holdTimer);
  });

  const stopTouchScroll = (e: TouchEvent) => {
    if (e.cancelable) e.preventDefault();
  };

  function endChipDrag() {
    clearTimeout(holdTimer);
    chipScroll.stop();
    window.removeEventListener('touchmove', stopTouchScroll);
    chipDrag = null;
  }

  function activateChipDrag(el: HTMLElement) {
    if (!chipDrag || chipDrag.active) return;
    chipDrag = { ...chipDrag, active: true };
    try {
      el.setPointerCapture?.(chipDrag.pointer);
    } catch {
      // a pointer that is already gone
    }
    window.addEventListener('touchmove', stopTouchScroll, { passive: false });
  }

  /** `grip`: the toolbar's drag handle: the drag starts at once, also by touch. */
  function chipDragStart(e: PointerEvent, id: string, grip = false) {
    if (!editable || (e.pointerType === 'mouse' && e.button !== 0)) return;
    if (!grip && (e.target as HTMLElement).closest('button, a, input, select')) return;
    chipClickBlocked = false;
    const touch = e.pointerType !== 'mouse';
    const el = e.currentTarget as HTMLElement;
    chipDrag = { id, pointer: e.pointerId, touch, sx: e.clientX, sy: e.clientY, active: false, over: null, before: true };
    if (grip) {
      e.preventDefault();
      activateChipDrag(el);
    } else if (touch) holdTimer = setTimeout(() => activateChipDrag(el), HOLD_MS);
  }

  /** The chip nearest to the pointer in the wrapped row layout, and whether the pointer is before its middle. */
  function chipTarget2d(x: number, y: number, dragged: string): { id: string; before: boolean } | null {
    let best: { id: string; before: boolean; d: number } | null = null;
    for (const el of canvas?.querySelectorAll<HTMLElement>('.chips [data-chip]') ?? []) {
      const id = el.dataset.chip;
      if (!id || id === dragged) continue;
      const r = el.getBoundingClientRect();
      const dx = Math.max(r.left - x, 0, x - r.right);
      const dy = Math.max(r.top - y, 0, y - r.bottom);
      // Rows weigh more than columns: the pointer belongs to the row it is in first.
      const d = dx * dx + dy * dy * 4;
      if (!best || d < best.d) best = { id, before: x < r.left + r.width / 2, d };
    }
    return best ? { id: best.id, before: best.before } : null;
  }

  function chipDragMove(e: PointerEvent) {
    if (!chipDrag || e.pointerId !== chipDrag.pointer) return;
    if (!chipDrag.active) {
      const far = Math.hypot(e.clientX - chipDrag.sx, e.clientY - chipDrag.sy) >= DRAG_PX;
      if (!far) return;
      if (chipDrag.touch) return endChipDrag(); // the page scrolls
      activateChipDrag(e.currentTarget as HTMLElement);
    }
    chipScroll.update(e.clientY);
    const target = chipTarget2d(e.clientX, e.clientY, chipDrag!.id);
    chipDrag = { ...chipDrag!, over: target?.id ?? null, before: target?.before ?? true };
  }

  function chipDragEnd(e: PointerEvent) {
    if (!chipDrag || e.pointerId !== chipDrag.pointer) return;
    const { id, over, before, active } = chipDrag;
    endChipDrag();
    if (active) chipClickBlocked = true;
    if (!active || !over) return;
    const next = reorderChip(chips, id, over, before);
    if (next === chips) return;
    drafts.applySubheader(next);
    notice = '';
    const c = chips.find((x) => x.id === id);
    if (c) say(t('editor.announce.chip_moved', { title: chipTitle(c), n: next.findIndex((x) => x.id === id) + 1, total: next.length }));
  }

  /**
   * Keys on a chip: the arrows move it (on the chip itself; Alt/Ctrl + arrow also from
   * its toolbar), Enter/Space open its toolbar, Delete removes it.
   */
  function chipKey(e: KeyboardEvent, c: SubWidgetV3) {
    if (!editable) return;
    const own = e.target === e.currentTarget;
    const arrow = e.key === 'ArrowLeft' || e.key === 'ArrowRight';
    if (arrow && (own || e.altKey || e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      moveChipBy(c, e.key === 'ArrowLeft' ? -1 : 1);
    } else if (own && (e.key === 'Enter' || e.key === ' ')) {
      e.preventDefault();
      selectChip(c.id);
    } else if (own && (e.key === 'Delete' || e.key === 'Backspace')) {
      e.preventDefault();
      removeChip(c);
    }
  }

  function selectChip(id: string) {
    selectedChipId = id;
    selectedId = null;
  }

  function focusChip(id: string) {
    void tick().then(() => document.querySelector<HTMLElement>(`.chips [data-chip="${CSS.escape(id)}"]`)?.focus());
  }

  /** A copy right behind the chip (own id and own settings, one undo step). */
  function duplicateChip(c: SubWidgetV3) {
    if (!layout || chips.length >= MAX_CHIPS) return;
    const id = newChipId(layout, chips, drafts.usedIds);
    const at = chips.findIndex((x) => x.id === c.id);
    const copy = { ...structuredClone($state.snapshot(c)), id } as SubWidgetV3;
    drafts.applySubheader([...chips.slice(0, at + 1), copy, ...chips.slice(at + 1)]);
    notice = '';
    selectChip(id);
    say(t('editor.announce.duplicated', { title: chipTitle(c) }));
    focusChip(id);
  }

  /** What an info_value chip is bound to, as text ("" : nothing). */
  function chipTarget(c: SubWidgetV3): string {
    if (!c.capability_id) return '';
    const b = boundCapabilities(c as WidgetV2, devices).find((x) => x.cap.id === c.capability_id);
    return b ? (b.cap.name ? `${displayName(b.device.name)}: ${b.cap.name}` : displayName(b.device.name)) : '';
  }

  function moveTabBy(id: string, delta: number) {
    drafts.moveTab(id, delta);
    refocusMove('.tab-actions', delta);
  }

  function applyChip(c: SubWidgetV3, change: WidgetSettingsChange) {
    const next: SubWidgetV3 = { ...c };
    if (change.config) next.config = change.config;
    if (change.areaId !== undefined) {
      if (change.areaId) next.area_id = change.areaId;
      else delete next.area_id;
    }
    if (change.visibleIf !== undefined) {
      if (change.visibleIf) next.visible_if = change.visibleIf;
      else delete next.visible_if;
    }
    drafts.applySubheader(chips.map((x) => (x.id === c.id ? next : x)));
    notice = '';
    chipConfigId = null;
  }

  function removeChip(c: SubWidgetV3) {
    const rest = chips.filter((x) => x.id !== c.id);
    const at = chips.findIndex((x) => x.id === c.id);
    drafts.applySubheader(rest);
    notice = '';
    chipConfigId = null;
    if (selectedChipId === c.id) selectedChipId = null;
    say(t('editor.announce.removed_undo', { title: chipTitle(c) }));
    const next = rest[Math.min(at, rest.length - 1)];
    if (next) focusChip(next.id);
  }

  // --- tabs ------------------------------------------------------------------

  const tabName = (x: { title: string }) => x.title || t('editor.tabs.default_title');
  const tabFormId = `tabform-${Math.random().toString(36).slice(2)}`;

  function selectTab(id: string) {
    selectedId = null;
    configOpen = false;
    chipConfigId = null;
    drafts.selectTab(id);
  }

  function submitTab(e?: Event) {
    e?.preventDefault();
    if (!tabDialog || !tabDialog.title.trim()) return;
    const { id, title } = tabDialog;
    tabDialog = null;
    if (id) drafts.renameTab(id, title);
    else {
      selectedId = null;
      configOpen = false;
      drafts.addTab(title, t('editor.tabs.default_title'));
    }
    notice = '';
  }

  function deleteTab(id: string) {
    const x = drafts.tabs.find((tb) => tb.id === id);
    if (!x) return;
    confirmer.ask(t('editor.tabs.delete_confirm', { title: tabName(x) }), () => {
      selectedId = null;
      configOpen = false;
      chipConfigId = null;
      drafts.removeTab(id);
      notice = '';
      void tick().then(() => document.querySelector<HTMLElement>('.tabbar [aria-pressed="true"]')?.focus());
    }, t('editor.tabs.delete'));
  }

  // --- toolbar -------------------------------------------------------------

  async function selectFF(ff: FormFactor) {
    selectedId = null;
    configOpen = false;
    chipConfigId = null;
    await drafts.select(ff);
  }

  function removeOwn() {
    const ff = t(`editor.ff.${drafts.ff}`);
    confirmer.ask(t('editor.remove_own_confirm', { ff }), async () => {
      await drafts.removeOwn();
    }, t('editor.remove_own'));
  }

  function discard() {
    confirmer.ask(t('editor.discard_confirm'), async () => {
      selectedId = null;
      configOpen = false;
      chipConfigId = null;
      await drafts.discard();
    }, t('editor.discard'));
  }

  async function save() {
    notice = '';
    const r = await drafts.save();
    if (r === 'saved') notice = t('editor.saved');
  }

  function close() {
    const dirty = drafts.anyDirty;
    const done = () => {
      leaving = true;
      // Also after a save that stopped part-way: what was stored must be shown.
      // The page then shows the tab edited last (a discarded new tab does not exist).
      onclose(drafts.storedAny, dirty ? undefined : drafts.tabId);
    };
    if (dirty) confirmer.ask(t('editor.close_confirm'), done, t('editor.discard'));
    else done();
  }

  // Undo/redo shortcuts, not while typing into a field or a dialog is open.
  function onWindowKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && chipDrag?.active) {
      e.preventDefault();
      endChipDrag();
      return;
    }
    if (e.key === 'Escape' && selectedChipId && !paletteOpen && !chipConfigId && !tabDialog && !confirmer.current) {
      const id = selectedChipId;
      selectedChipId = null;
      focusChip(id);
      return;
    }
    if (e.key === 'Escape' && selectedId && !paletteOpen && !configOpen && !chipConfigId && !tabDialog && !confirmer.current) {
      selectedId = null;
      return;
    }
    if (!(e.ctrlKey || e.metaKey) || e.altKey || paletteOpen || configOpen || chipConfigId || tabDialog || confirmer.current) return;
    const el = e.target as HTMLElement | null;
    if (el?.closest('input, textarea, select, [contenteditable="true"]')) return;
    const k = e.key.toLowerCase();
    if (k === 'z' && !e.shiftKey) {
      if (!drafts.canUndo) return;
      e.preventDefault();
      drafts.undo();
      say(t('editor.announce.undo'));
    } else if ((k === 'z' && e.shiftKey) || k === 'y') {
      if (!drafts.canRedo) return;
      e.preventDefault();
      drafts.redo();
      say(t('editor.announce.redo'));
    }
  }

  // Leaving with unsaved changes: closing/reloading the tab gets the
  // browser's own prompt (SvelteKit maps a cancelled "leave" to
  // beforeunload); in-app navigation asks here and continues on consent.
  beforeNavigate((nav) => {
    if (leaving || !drafts.anyDirty) return;
    nav.cancel();
    if (nav.type === 'leave') return;
    const to = nav.to?.url;
    if (!to) return;
    confirmer.ask(t('editor.leave_confirm'), async () => {
      leaving = true;
      if (nav.willUnload) location.href = to.href;
      else await goto(to);
    }, t('editor.leave'));
  });

  // Fit/kiosk: warn when the content is taller than the screen.
  let viewport = $state(typeof window === 'undefined' ? 0 : window.innerHeight);
  const overflow = $derived.by(() => {
    if (!layout?.fit || !probeRow || !probeGap || !probeHeading || !probeTabBar || !probeSubheader || !topMark || viewport === 0) return false;
    const h = contentHeight(layout, cols, probeRow.offsetHeight, probeGap.offsetHeight, probeHeading.offsetHeight, probeHeading.offsetHeight);
    const chrome = viewChrome(measureChrome(topMark), probeTabBar.offsetHeight, probeSubheader.offsetHeight, drafts.tabs.length, chips.length);
    return h + chrome > viewport;
  });
</script>

<svelte:window onkeydown={onWindowKey} onresize={() => (viewport = window.innerHeight)} />

<div class="top-mark" bind:this={topMark}></div>
<Toolbar
  {drafts}
  {template}
  onselect={(ff) => void selectFF(ff)}
  oncreateown={() => drafts.createOwn()}
  onremoveown={removeOwn}
  onadd={() => openPalette('grid')}
  onfit={(fit) => layout && apply({ ...layout, fit })}
  ondiscard={discard}
  onsave={() => void save()}
  onclose={close}
/>

<p id={helpId} class="sr-only">{t('editor.tile_help')}</p>
<p class="sr-only" aria-live="polite">{announce}</p>
<div class="probes" aria-hidden="true">
  <div bind:this={probeRow} style:height="var(--tile-row)"></div>
  <div bind:this={probeGap} style:height="var(--tile-gap)"></div>
  <div bind:this={probeHeading} style:height="calc(var(--font-size-s) * 1.5 + var(--space-2) * 2 + var(--space-4))"></div>
  <!-- The view's tab bar (tab height, border, margin) and one row of chips (chip height, margin). -->
  <div bind:this={probeTabBar} style:height="calc(2.75rem + 1px + var(--space-4))"></div>
  <div bind:this={probeSubheader} style:height="calc(2.75rem + var(--space-4))"></div>
</div>

{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if template}
  <!-- Not reached from the dashboard (no edit button on standard dashboards); a fallback. -->
  <div class="card notice-box">
    <p>{t('editor.template')} <a href="/admin/dashboards">{t('admin.dashboards.title')}</a></p>
  </div>
{:else if !layout}
  {#if drafts.loadError}
    <p class="error" role="alert">{drafts.loadError}</p>
    <button type="button" onclick={() => drafts.load(drafts.ff)}>{t('common.retry')}</button>
  {:else}
    <p class="meta">{t('common.loading')}</p>
  {/if}
{:else}
  {#if drafts.conflict}
    <div class="alert" role="alert">
      <span>{t('editor.conflict')}</span>
      <button type="button" onclick={() => drafts.load(drafts.ff)}>{t('editor.reload')}</button>
    </div>
  {/if}
  {#if drafts.error}<p class="error" role="alert">{drafts.error}</p>{/if}
  {#if notice}<p class="meta" role="status">{notice}</p>{/if}
  {#if !editable && drafts.inheritedFrom}
    <p class="meta" role="note">
      {t('editor.inherited_readonly', { from: t(`editor.ff.${drafts.inheritedFrom}`), ff: t(`editor.ff.${drafts.ff}`) })}
    </p>
  {/if}
  {#if overflow}<p class="warn" role="status">{t('editor.fit_overflow')}</p>{/if}

  <!-- The tabs belong to the dashboard: changes apply to every form factor. -->
  <div class="tabbar" role="group" aria-label={t('editor.tabs.label')}>
    {#each drafts.tabs as x, i (x.id)}
      <button type="button" class="tab" aria-pressed={drafts.tabId === x.id} onclick={() => selectTab(x.id)}>{tabName(x)}</button>
      {#if drafts.tabId === x.id}
        <span class="tab-actions">
          <button type="button" class="secondary icon" aria-label={t('editor.tabs.rename')} title={t('editor.tabs.rename')}
            onclick={() => (tabDialog = { id: x.id, title: x.title })}><Icon path={mdiPencil} size="1.1em" /></button>
          <button type="button" class="secondary icon" disabled={i === 0} aria-label={t('editor.tabs.left')} title={t('editor.tabs.left')}
            data-move="-1" onclick={() => moveTabBy(x.id, -1)}><Icon path={mdiArrowLeft} size="1.1em" /></button>
          <button type="button" class="secondary icon" disabled={i === drafts.tabs.length - 1} aria-label={t('editor.tabs.right')} title={t('editor.tabs.right')}
            data-move="1" onclick={() => moveTabBy(x.id, 1)}><Icon path={mdiArrowRight} size="1.1em" /></button>
          {#if drafts.tabs.length > 1}
            <button type="button" class="secondary icon" aria-label={t('editor.tabs.delete')} title={t('editor.tabs.delete')}
              onclick={() => deleteTab(x.id)}><Icon path={mdiDelete} size="1.1em" /></button>
          {/if}
        </span>
      {/if}
    {/each}
    <button type="button" class="secondary add-tab" disabled={drafts.tabs.length >= MAX_TABS} onclick={() => (tabDialog = { id: null, title: '' })}
      ><Icon path={mdiPlus} size="1.1em" /> {t('editor.tabs.add')}</button
    >
  </div>

  <!-- svelte-ignore a11y_no_static_element_interactions (a click beside the tiles only clears the selection) -->
  <div
    class="workspace"
    onpointerdown={(e) => {
      if (!(e.target as HTMLElement).closest('[data-edit-tile], button, input, select, [data-chip]')) {
        selectedId = null;
        selectedChipId = null;
      }
    }}
  >
    <div class="canvas" bind:this={canvas} style:max-width={WIDTH[drafts.ff]} data-form-factor={drafts.ff}>
      {#if editable || chips.length > 0}
        <section class="esub" aria-label={t('editor.subheader.label')}>
          {#if chips.length === 0}<p class="meta empty">{t('editor.subheader.empty')}</p>{/if}
          <ul class="chips">
            {#each chips as c, i (c.id)}
              {@const title = chipTitle(c)}
              {@const r = resolveChip(c as SubWidget, devices)}
              {@const conditional = !!visibleIfOf(c)}
              {@const dimmed = conditional && !chipConditionOk(c, capsById, $states)}
              {@const drop = chipDrag?.active && chipDrag.over === c.id ? (chipDrag.before ? 'before' : 'after') : ''}
              {@const selected = selectedChipId === c.id}
              {#snippet bar()}
                {#if editable}
                  <TileTools
                    {title}
                    below
                    ongrip={(e) => chipDragStart(e, c.id, true)}
                    gripMove={chipDragMove}
                    gripUp={chipDragEnd}
                    gripCancel={endChipDrag}
                    onleft={() => moveChipBy(c, -1)}
                    onright={() => moveChipBy(c, 1)}
                    leftDisabled={i === 0}
                    rightDisabled={i === chips.length - 1}
                    canDuplicate={chips.length < MAX_CHIPS}
                    onconfig={() => {
                      selectChip(c.id);
                      chipConfigId = c.id;
                    }}
                    onduplicate={() => duplicateChip(c)}
                    onremove={() => removeChip(c)}
                  />
                {/if}
              {/snippet}
              {#if r}
                <ChipFrame
                  widget={c as SubWidget}
                  entry={r.entry}
                  bound={r.bound}
                  formFactor={drafts.ff}
                  onDetails={() => {}}
                  preview
                  {conditional}
                  {dimmed}
                  dragging={chipDrag?.active === true && chipDrag.id === c.id}
                  {drop}
                  {bar}
                  {selected}
                  role={editable ? 'group' : undefined}
                  aria-roledescription={editable ? t('editor.chip') : undefined}
                  aria-label={editable ? title : undefined}
                  tabindex={editable ? 0 : undefined}
                  title={t('editor.subheader.drag', { title })}
                  data-chip={c.id}
                  onclick={(e: MouseEvent) => {
                    if (editable && !chipClickBlocked && !(e.target as HTMLElement).closest('.tools')) selectChip(c.id);
                  }}
                  onpointerdown={(e: PointerEvent) => chipDragStart(e, c.id)}
                  onpointermove={chipDragMove}
                  onpointerup={chipDragEnd}
                  onpointercancel={endChipDrag}
                  onkeydown={(e: KeyboardEvent) => chipKey(e, c)}
                />
              {:else}
                <!-- A chip that cannot be shown (unknown type, nothing the viewer may see): its name, to fix or remove it. -->
                <!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_no_noninteractive_tabindex -->
                <li
                  class="chip-fallback"
                  class:broken={chipBroken(c) !== null}
                  class:selected
                  class:dragging={chipDrag?.active === true && chipDrag.id === c.id}
                  class:drop-before={drop === 'before'}
                  class:drop-after={drop === 'after'}
                  role="group"
                  aria-roledescription={t('editor.chip')}
                  aria-label={title}
                  tabindex={editable ? 0 : -1}
                  data-chip={c.id}
                  title={t('editor.subheader.drag', { title })}
                  onclick={(e: MouseEvent) => {
                    if (editable && !chipClickBlocked && !(e.target as HTMLElement).closest('.tools')) selectChip(c.id);
                  }}
                  onpointerdown={(e) => chipDragStart(e, c.id)}
                  onpointermove={chipDragMove}
                  onpointerup={chipDragEnd}
                  onpointercancel={endChipDrag}
                  onkeydown={(e) => chipKey(e, c)}
                >
                  <span class="chip-title">{title}</span>
                  {@render bar()}
                </li>
              {/if}
            {/each}
            {#if editable}
              <li>
                <button type="button" class="secondary" disabled={chips.length >= MAX_CHIPS} onclick={() => openPalette('subheader')}
                  ><Icon path={mdiPlus} size="1.1em" /> {t('editor.subheader.add')}</button
                >
              </li>
            {/if}
          </ul>
        </section>
      {/if}
      <div class="sections" style:--dash-cols={cols}>
      {#each layout.sections as section, i (section.id)}
        {@const name = section.title || t('editor.section_untitled')}
        {@const rows = rowCount(section.widgets)}
        {@const shownRows = rowCount(shown?.sections.find((x) => x.id === section.id)?.widgets ?? section.widgets)}
        {@const sc = sectionCols(section, cols)}
        <section
          class="esection"
          class:dragging={sectionDrag?.id === section.id}
          class:drop-before={sectionDrag?.over === section.id && sectionDrag.before}
          class:drop-after={sectionDrag?.over === section.id && !sectionDrag.before}
          aria-label={name}
          data-esection={section.id}
          data-span={sc}
          style:grid-column="span {sc}"
        >
          <header>
            {#if editable}
              <span
                class="section-handle"
                title={t('editor.section_drag', { title: name })}
                aria-hidden="true"
                onpointerdown={(e) => sectionDragStart(e, section.id)}
                onpointermove={sectionDragMove}
                onpointerup={sectionDragEnd}
                onpointercancel={() => {
                  sectionDrag = null;
                  sectionScroll.stop();
                }}><Icon path={mdiDrag} size="1.2em" /></span
              >
              <input
                class="title"
                type="text"
                value={section.title}
                placeholder={t('editor.section_untitled')}
                aria-label={t('editor.section_title')}
                data-section-title={section.id}
                onchange={(e) => apply(renameSection(layout, section.id, e.currentTarget.value.trim()))}
              />
              <select
                class="width"
                aria-label={t('editor.section_width', { title: name })}
                value={String(sc >= cols ? 0 : sc)}
                onchange={(e) => setWidth(section.id, Number(e.currentTarget.value))}
              >
                {#each widths as c (c.w)}<option value={String(c.w)}>{widthLabel(c.w)}</option>{/each}
                {#if sc < cols && !widths.some((c) => c.w === sc)}<option value={String(sc)}>{widthLabel(sc)}</option>{/if}
              </select>
              <button type="button" class="secondary icon updown" disabled={i === 0} aria-label={t('editor.section_up', { title: name })}
                onclick={() => apply(moveSection(layout, section.id, -1))}><Icon path={mdiArrowUp} size="1.1em" /></button>
              <button type="button" class="secondary icon updown" disabled={i === layout.sections.length - 1} aria-label={t('editor.section_down', { title: name })}
                onclick={() => apply(moveSection(layout, section.id, 1))}><Icon path={mdiArrowDown} size="1.1em" /></button>
              <button type="button" class="secondary icon" aria-label={t('editor.section_delete', { title: name })}
                onclick={() => deleteSection(section.id, section.title, section.widgets.length)}><Icon path={mdiDelete} size="1.1em" /></button>
            {:else if section.title}
              <h2>{section.title}</h2>
            {/if}
          </header>
          {#if section.widgets.length === 0}
            <p class="meta empty">{t('editor.section_empty')}</p>
          {/if}
          <div
            class="grid"
            data-section-grid={section.id}
            data-cols={sc}
            data-rows={rows}
            style:--cols={sc}
            style:grid-template-rows="repeat({shownRows + (editable ? 1 : 0)}, var(--tile-row))"
          >
            {#if editable}
              <!-- The visible grid: one cell per column and row (a spare row below to drop into). -->
              <div class="cells" aria-hidden="true" class:active={dragId !== null}>
                {#each { length: sc * (shownRows + 1) } as _, i (i)}<i></i>{/each}
              </div>
            {/if}
            {#if placeholder && placeholder.sectionId === section.id}
              <div
                class="placeholder"
                aria-hidden="true"
                data-placeholder
                style:grid-area="{placeholder.y + 1} / {placeholder.x + 1} / span {placeholder.h} / span {placeholder.w}"
              ></div>
            {/if}
            {#each section.widgets as w (w.id)}
              {@const info = infos.get(w.id)}
              {#if info && w.x !== undefined && w.y !== undefined}
                <EditTile
                  widget={shownTile(w as WidgetV2 & { x: number; y: number })}
                  sectionId={section.id}
                  cols={sc}
                  title={info.title}
                  broken={info.broken}
                  entry={info.entry}
                  bound={info.bound}
                  formFactor={drafts.ff}
                  {editable}
                  selected={selectedId === w.id}
                  limits={limitsOf(info.entry?.spec)}
                  {helpId}
                  onpreview={(target) => previewDrag(w, target)}
                  onresizepreview={(size) => previewSize(w, size)}
                  onduplicate={() => duplicate(w)}
                  onselect={() => {
                    selectedId = w.id;
                    selectedChipId = null;
                  }}
                  onkey={(e) => onTileKey(e, w)}
                  onmove={(x, y) => moveTo(w, x, y)}
                  onmovesection={(sid, x, y) => moveAcross(w, sid, x, y)}
                  onresize={(nw, nh) => resizeTo(w, nw, nh)}
                  onconfig={() => {
                    selectedId = w.id;
                    configOpen = true;
                  }}
                  onremove={() => remove(w.id)}
                />
              {/if}
            {/each}
          </div>
        </section>
      {/each}
      </div>
      {#if editable}
        <div class="row add">
          <button type="button" class="secondary" onclick={newSection}><Icon path={mdiPlus} size="1.1em" /> {t('editor.add_section')}</button>
          <button type="button" class="secondary" onclick={() => openPalette('grid')}><Icon path={mdiPlus} size="1.1em" /> {t('editor.add_widget')}</button>
        </div>
      {/if}
    </div>

  </div>

  {#if configOpen && selected && editable}
    {@const w = selected.widget}
    {@const info = infos.get(w.id)}
    {@const fromSection = selected.section.id}
    {#key w.id}
      <WidgetSettings
        widget={w}
        spec={info?.entry?.spec}
        title={info?.title ?? w.type}
        target={info?.target ?? ''}
        broken={info?.broken ?? null}
        typeChoices={typeChoicesFor(w)}
        sections={sectionChoices}
        sectionId={fromSection}
        onapply={(change) => applySettings(w, fromSection, change)}
        onremove={() => remove(w.id)}
        oncancel={() => closeSettings(w.id)}
      />
    {/key}
  {/if}

  {#if chipConfigId && editable}
    {@const c = chips.find((x) => x.id === chipConfigId)}
    {#if c}
      {@const entry = getWidget(c.type)}
      {#key c.id}
        <WidgetSettings
          widget={c}
          spec={entry?.spec}
          title={chipTitle(c)}
          target={chipTarget(c)}
          broken={chipBroken(c)}
          typeChoices={entry ? [entry] : []}
          sections={[]}
          sectionId=""
          areas={ROOM_TYPES.has(c.type) ? areas : undefined}
          onapply={(change) => applyChip(c, change)}
          onremove={() => removeChip(c)}
          oncancel={() => (chipConfigId = null)}
        />
      {/key}
    {/if}
  {/if}

  {#if paletteOpen && paletteZone === 'subheader'}
    <ChipPalette
      entries={chipEntries}
      title={t('editor.subheader.add')}
      searchHint={t('editor.subheader.search_hint')}
      formFactor={drafts.ff}
      {cols}
      onadd={(entry, type) => addChip(entry, type)}
      oncancel={() => (paletteOpen = false)}
    />
  {:else if paletteOpen}
    <AddWidget
      {devices}
      {areas}
      {floors}
      sections={sectionChoices}
      sectionId={paletteSection}
      formFactor={drafts.ff}
      {cols}
      background={previewBackground}
      onadd={add}
      oncancel={() => (paletteOpen = false)}
    />
  {/if}
{/if}

{#if tabDialog}
  <Dialog title={tabDialog.id ? t('editor.tabs.rename') : t('editor.tabs.add')} oncancel={() => (tabDialog = null)}>
    <form id={tabFormId} onsubmit={submitTab}>
      <label class="field">
        <span>{t('editor.tabs.title')}</span>
        <input type="text" bind:value={tabDialog.title} maxlength={MAX_TAB_TITLE} required autocomplete="off" />
      </label>
    </form>
    {#snippet footer()}
      <button type="button" class="secondary" onclick={() => (tabDialog = null)}>{t('common.cancel')}</button>
      <button type="button" disabled={!tabDialog?.title.trim()} onclick={() => submitTab()}
        >{tabDialog?.id ? t('editor.config.apply') : t('editor.palette.add')}</button
      >
    {/snippet}
  </Dialog>
{/if}

<ConfirmHost c={confirmer} />

<style>
  .sr-only,
  .probes {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .probes {
    width: 0;
    height: auto;
    visibility: hidden;
    pointer-events: none;
  }
  .alert {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    margin-bottom: var(--space-3);
    border: 2px solid var(--color-problem);
    border-radius: var(--radius-m);
    background: var(--color-surface);
  }
  .warn {
    color: var(--color-warn);
    margin: 0 0 var(--space-3);
  }
  .notice-box p {
    margin-top: 0;
  }
  .workspace {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: var(--space-4);
  }
  @media (max-width: 640px) {
    /* Room below the content for the floating "Widget hinzufügen" button. */
    .workspace {
      padding-bottom: 5rem;
    }
  }
  .canvas {
    flex: 1 1 20rem;
    min-width: 0;
    width: 100%;
  }
  /* Sections on the dashboard's columns: side by side by their width, wrapping into rows. */
  /* In the editor a section fills its row's height, so the space below a
     short section beside a tall one is still a drop target. */
  .sections {
    display: grid;
    grid-template-columns: repeat(var(--dash-cols), minmax(0, 1fr));
    column-gap: var(--tile-gap);
    row-gap: var(--space-4);
    align-items: stretch;
  }
  .esection {
    min-width: 0;
    border-radius: var(--radius-l);
  }
  .esection.dragging {
    opacity: 0.55;
  }
  .esection.drop-before {
    box-shadow: -3px -3px 0 0 var(--color-accent);
  }
  .esection.drop-after {
    box-shadow: 3px 3px 0 0 var(--color-accent);
  }
  .section-handle {
    flex: none;
    display: inline-flex;
    align-items: center;
    padding: var(--space-2) 2px;
    color: var(--color-text-muted);
    cursor: grab;
    touch-action: none;
  }
  .width {
    flex: none;
    width: auto;
    padding-inline: var(--space-2);
  }
  /* The grid of another section a tile is held over. */
  .grid:global([data-drop-over]) {
    outline: 2px dashed var(--color-accent);
    outline-offset: 2px;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    margin-bottom: var(--space-2);
  }
  /* Section header: a quiet title field and small icon buttons, not a form row. */
  header .title {
    border-color: transparent;
    background: transparent;
    font-weight: 600;
    font-size: var(--font-size-s);
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  header .title:hover,
  header .title:focus {
    border-color: var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
  }
  header .width {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    border-color: transparent;
    background: transparent;
  }
  header .width:hover,
  header .width:focus {
    border-color: var(--color-border);
    background: var(--color-surface-raised);
  }
  header .icon {
    background: transparent;
    border-color: transparent;
    box-shadow: none;
    color: var(--color-text-muted);
  }
  /* Phone: the drag handle reorders sections; the arrow buttons would wrap the header. */
  @media (max-width: 600px) {
    header {
      flex-wrap: nowrap;
    }
    header .updown {
      display: none;
    }
  }
  header .icon:hover:not(:disabled) {
    background: var(--color-accent-soft);
    color: var(--color-text);
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .title {
    flex: 1 1 6rem;
    min-width: 0;
  }
  .icon {
    display: inline-flex;
    align-items: center;
    padding: var(--space-2);
  }
  .empty {
    margin: 0 0 var(--space-2);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    grid-auto-rows: var(--tile-row);
    gap: var(--tile-gap);
    border-radius: var(--radius-l);
    min-height: var(--tile-row);
    position: relative;
  }
  /* The visible grid while editing: every cell as a faint dashed slot, brighter while a tile is held. */
  .cells {
    grid-area: 1 / 1 / -1 / -1;
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    grid-auto-rows: var(--tile-row);
    gap: var(--tile-gap);
    pointer-events: none;
  }
  .cells i {
    border-radius: var(--radius-m);
    border: 1px dashed color-mix(in srgb, var(--color-text-muted) 38%, transparent);
    background: color-mix(in srgb, var(--color-text-muted) 5%, transparent);
    transition: border-color 0.15s, background 0.15s;
  }
  .cells.active i {
    border-color: color-mix(in srgb, var(--color-accent) 45%, transparent);
    background: color-mix(in srgb, var(--color-accent) 7%, transparent);
  }
  /* Where the held tile would land. */
  .placeholder {
    /* Above the resting tiles (it only ever overlaps the empty cells and the lifted tile, which is see-through), so it is never hidden. */
    position: relative;
    z-index: 1;
    border-radius: var(--radius-l);
    border: 2px dashed var(--color-accent);
    background: color-mix(in srgb, var(--color-accent) 22%, transparent);
    pointer-events: none;
    transition: grid-area 0.12s;
  }
  .add {
    margin-top: var(--space-4);
  }
  /* Tab bar: the tabs as toggle buttons, the edited one with its actions. */
  .tabbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    margin-bottom: var(--space-3);
    padding-bottom: var(--space-2);
    border-bottom: 1px solid var(--color-border);
  }
  .tab {
    background: transparent;
    color: var(--color-text-muted);
    border: 1px solid transparent;
    border-radius: var(--radius-m);
  }
  .tab[aria-pressed='true'] {
    color: var(--color-text);
    border-color: var(--color-accent);
    font-weight: 600;
  }
  .tab-actions {
    display: inline-flex;
    gap: 2px;
    margin-inline-end: var(--space-2);
  }
  .add-tab {
    margin-inline-start: auto;
  }
  /* Subheader: the chips of the tab in their order, wrapping. */
  .esub {
    margin-bottom: var(--space-4);
    padding: var(--space-2);
    border: 1px dashed var(--color-border);
    border-radius: var(--radius-l);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: var(--space-3) var(--space-2);
    list-style: none;
    margin: 0;
    padding: 0;
  }
  /* A chip without a preview (broken): its name and the same controls. */
  .chip-fallback {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-1);
    padding: var(--space-2) var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-l);
    background: var(--color-surface);
    font-size: var(--font-size-s);
    cursor: grab;
    user-select: none;
  }
  .chip-fallback.broken {
    border-color: var(--color-problem);
  }
  .chip-fallback.dragging {
    opacity: 0.5;
  }
  .chip-fallback.drop-before {
    box-shadow: -3px 0 0 0 var(--color-accent);
  }
  .chip-fallback.drop-after {
    box-shadow: 3px 0 0 0 var(--color-accent);
  }
  .chip-title {
    margin-inline-end: var(--space-1);
  }
  .chip-fallback {
    position: relative;
  }
  .chip-fallback:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .chip-fallback.selected {
    box-shadow: 0 0 0 2px var(--color-accent);
  }
  /* The toolbar (TileTools) of a broken chip shows like that of a preview chip. */
  .chip-fallback:focus-within :global(.tools),
  .chip-fallback.selected :global(.tools) {
    display: flex;
  }
  .chip-fallback.dragging :global(.tools) {
    display: none;
  }
  @media (hover: hover) {
    .chip-fallback:hover :global(.tools) {
      display: flex;
    }
  }
  .field {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
</style>
