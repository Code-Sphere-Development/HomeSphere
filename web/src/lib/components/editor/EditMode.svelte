<script lang="ts">
  import { mdiArrowDown, mdiArrowUp, mdiDelete, mdiDrag, mdiPlus } from '@mdi/js';
  import { onDestroy, onMount, tick } from 'svelte';
  import { beforeNavigate, goto } from '$app/navigation';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreas } from '$lib/admin/types';
  import { convertDashboard, type Dashboard } from '$lib/dashboards';
  import type { Area, Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import type { FormFactor } from '$lib/formfactor';
  import { locale, t } from '$lib/i18n';
  import { columns, move, moveToSectionAt, place, resize, sectionCols, setSectionWidth, type LayoutV2, type WidgetV2 } from '$lib/layout';
  import { createCapabilityWatcher } from '$lib/live';
  import '$lib/widgets/builtin';
  import { boundCapabilities } from '$lib/widgets/host';
  import { foreignWidgetsState } from '$lib/widgets/loader';
  import { getWidget, listWidgets, widgetRevision } from '$lib/widgets/registry';
  import ConfirmHost from '../admin/ConfirmHost.svelte';
  import Icon from '../Icon.svelte';
  import WidgetSettings, { type WidgetSettingsChange } from './WidgetSettings.svelte';
  import { createAutoScroll } from './autoscroll';
  import { EditorDrafts } from './drafts.svelte';
  import EditTile from './EditTile.svelte';
  import {
    addSection,
    addWidget,
    brokenReason,
    contentHeight,
    defaultSize,
    findWidget,
    keyEdit,
    limitsOf,
    moveSection,
    moveToSection,
    newId,
    removeSection,
    removeWidget,
    renameSection,
    reorderSection,
    updateWidget,
    widthChoices
  } from './ops';
  import Palette from './Palette.svelte';
  import Toolbar from './Toolbar.svelte';
  import { templateExportHref } from '$lib/market';
  import { paletteEntries, type PaletteEntry } from './palette';

  /**
   * Edit mode of a dashboard (admins only), shown in place of the grid.
   * Layouts are edited per form factor in memory (EditorDrafts) and saved
   * together; the preview shows the grid of the chosen form factor in its
   * width with the true positions (never compacted). Leaving with unsaved
   * changes asks first (in-app navigation and closing the tab).
   */
  let {
    dashboard,
    devices,
    formFactor,
    onclose,
    onconverted
  }: {
    dashboard: Dashboard;
    devices: Device[];
    /** The form factor to start with (the one of this screen). */
    formFactor: FormFactor;
    /** Edit mode ends; `saved`: something was stored (the view reloads). */
    onclose: (saved: boolean) => void;
    onconverted: (d: Dashboard) => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  const drafts = new EditorDrafts(dashboard.id, dashboard.slug);
  const confirmer = new Confirmer();
  const template = $derived(dashboard.template !== null);
  const helpId = `edit-help-${Math.random().toString(36).slice(2)}`;
  /** Preview width per form factor (desktop: the full width). */
  const WIDTH: Record<FormFactor, string> = { phone: '26rem', tablet: '48rem', desktop: 'none' };

  let areas = $state<Area[]>([]);
  let areasKnown = $state(false);
  let selectedId = $state<string | null>(null);
  let configOpen = $state(false);
  let paletteOpen = $state(false);
  let announce = $state('');
  let notice = $state('');
  let error = $state('');
  let leaving = false;
  let canvas = $state<HTMLDivElement>();
  let probeRow = $state<HTMLDivElement>();
  let probeGap = $state<HTMLDivElement>();
  let probeHeading = $state<HTMLDivElement>();

  onMount(() => {
    // svelte-ignore state_referenced_locally
    if (!template) void drafts.select(formFactor);
    listAreas()
      .then((a) => {
        areas = [...a].sort((x, y) => x.name.localeCompare(y.name, $locale) || x.id.localeCompare(y.id));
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
      target = b ? (b.cap.name ? `${b.device.name}: ${b.cap.name}` : b.device.name) : '';
    } else if (w.device_id) {
      target = devices.find((d) => d.id === w.device_id)?.name ?? '';
    } else if (w.area_id) {
      target = areas.find((a) => a.id === w.area_id)?.name ?? '';
    }
    return { title: target ? `${typeTitle}: ${target}` : typeTitle, target, entry, bound, broken };
  }

  // Live states for the previews.
  const capIds = $derived([...new Set([...infos.values()].flatMap((i) => i.bound.map((b) => b.cap.id)))]);
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(capIds));
  $effect(() => () => watcher.stop());

  const selected = $derived(selectedId && layout ? findWidget(layout, selectedId) : undefined);
  const sectionChoices = $derived(layout?.sections.map((s) => ({ id: s.id, title: s.title })) ?? []);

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
    say(t('editor.announce.removed', { title }));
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
    const r = addSection(layout, '');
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

  const entries = $derived.by(() => {
    void $widgetRevision; // foreign widgets arrive later
    return paletteOpen ? paletteEntries(devices, areas) : [];
  });
  const paletteSection = $derived(selected?.section.id ?? layout?.sections.at(-1)?.id ?? '');

  function add(entry: PaletteEntry, type: string, sectionId: string) {
    const reg = getWidget(type);
    if (!layout || !reg) return;
    let l: LayoutV2 = layout;
    let sid = l.sections.some((s) => s.id === sectionId) ? sectionId : '';
    if (!sid) {
      const r = addSection(l, '');
      l = r.layout;
      sid = r.id;
    }
    const id = newId(l, 'w');
    const w: WidgetV2 = { id, type, ...defaultSize(reg.spec, drafts.ff, cols), ...entry.ref };
    apply(addWidget(l, sid, w, cols));
    paletteOpen = false;
    selectedId = id;
    say(t('editor.announce.added', { title: entry.label }));
    focusTile(id);
  }

  // --- toolbar -------------------------------------------------------------

  async function selectFF(ff: FormFactor) {
    selectedId = null;
    configOpen = false;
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
      await drafts.discard();
    }, t('editor.discard'));
  }

  async function save() {
    notice = '';
    const r = await drafts.save();
    if (r === 'saved') notice = t('editor.saved');
  }

  function close() {
    const done = () => {
      leaving = true;
      // Also after a save that stopped part-way: what was stored must be shown.
      onclose(drafts.storedAny);
    };
    if (drafts.anyDirty) confirmer.ask(t('editor.close_confirm'), done, t('editor.discard'));
    else done();
  }

  function convert() {
    confirmer.ask(t('editor.convert_confirm'), async () => {
      error = '';
      try {
        onconverted(await convertDashboard(dashboard.id));
      } catch (e) {
        error = errorMessage(e);
      }
    }, t('editor.convert'));
  }

  // Undo/redo shortcuts, not while typing into a field or a dialog is open.
  function onWindowKey(e: KeyboardEvent) {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || paletteOpen || configOpen || confirmer.current) return;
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
    if (!layout?.fit || !probeRow || !probeGap || !probeHeading || viewport === 0) return false;
    const h = contentHeight(layout, cols, probeRow.offsetHeight, probeGap.offsetHeight, probeHeading.offsetHeight, probeHeading.offsetHeight);
    return h > viewport;
  });
</script>

<svelte:window onkeydown={onWindowKey} onresize={() => (viewport = window.innerHeight)} />

<Toolbar
  {drafts}
  {template}
  exportHref={templateExportHref(dashboard.id)}
  onselect={(ff) => void selectFF(ff)}
  oncreateown={() => drafts.createOwn()}
  onremoveown={removeOwn}
  onadd={() => (paletteOpen = true)}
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
</div>

{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if template}
  <div class="card notice-box">
    <p>{t('editor.template')}</p>
    <div class="actions"><button type="button" onclick={convert}>{t('editor.convert')}</button></div>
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

  <div class="workspace">
    <div class="canvas" bind:this={canvas} style:max-width={WIDTH[drafts.ff]} data-form-factor={drafts.ff}>
      <div class="sections" style:--dash-cols={cols}>
      {#each layout.sections as section, i (section.id)}
        {@const name = section.title || t('editor.section_untitled')}
        {@const rows = section.widgets.reduce((m, w) => Math.max(m, (w.y ?? 0) + w.h), 0)}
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
              <button type="button" class="secondary icon" disabled={i === 0} aria-label={t('editor.section_up', { title: name })}
                onclick={() => apply(moveSection(layout, section.id, -1))}><Icon path={mdiArrowUp} size="1.1em" /></button>
              <button type="button" class="secondary icon" disabled={i === layout.sections.length - 1} aria-label={t('editor.section_down', { title: name })}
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
            style:grid-template-rows="repeat({rows + (editable ? 1 : 0)}, var(--tile-row))"
          >
            {#each section.widgets as w (w.id)}
              {@const info = infos.get(w.id)}
              {#if info && w.x !== undefined && w.y !== undefined}
                <EditTile
                  widget={w as WidgetV2 & { x: number; y: number }}
                  sectionId={section.id}
                  cols={sc}
                  title={info.title}
                  broken={info.broken}
                  entry={info.entry}
                  bound={info.bound}
                  formFactor={drafts.ff}
                  {editable}
                  selected={selectedId === w.id}
                  {helpId}
                  onselect={() => (selectedId = w.id)}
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
          <button type="button" class="secondary" onclick={() => (paletteOpen = true)}><Icon path={mdiPlus} size="1.1em" /> {t('editor.add_widget')}</button>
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

  {#if paletteOpen}
    <Palette {entries} sections={sectionChoices} sectionId={paletteSection} onadd={add} oncancel={() => (paletteOpen = false)} />
  {/if}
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
    background-image: linear-gradient(var(--color-border) 1px, transparent 1px);
    background-size: 100% calc(var(--tile-row) + var(--tile-gap));
    min-height: var(--tile-row);
  }
  .add {
    margin-top: var(--space-4);
  }
</style>
