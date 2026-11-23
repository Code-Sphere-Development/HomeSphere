<script lang="ts">
  import { onDestroy } from 'svelte';
  import { mdiAlert, mdiClose, mdiCog, mdiResizeBottomRight } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import type { WidgetV2 } from '$lib/layout';
  import type { BoundCapability } from '$lib/widgets/contract';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Icon from '../Icon.svelte';
  import TileFrame from '../dashboard/TileFrame.svelte';
  import { createAutoScroll } from './autoscroll';
  import type { Broken } from './ops';

  /**
   * One tile in edit mode: a non-interactive preview of the widget (or the
   * reason it is broken) with handles. Dragging uses Pointer Events (mouse,
   * pen and touch) and shows a ghost snapped to the grid; the change is only
   * reported when the pointer is released. Dropped on the grid of another
   * section (`[data-section-grid]`), it moves there (`onmovesection`, with
   * the cell under the tile's top left corner). Keyboard editing is handled
   * by the editor through `onkey`.
   */
  let {
    widget,
    sectionId,
    cols,
    title,
    broken,
    entry,
    bound,
    formFactor,
    editable,
    selected,
    helpId,
    onselect,
    onkey,
    onmove,
    onmovesection,
    onresize,
    onconfig,
    onremove
  }: {
    widget: WidgetV2 & { x: number; y: number };
    /** The section the tile is in. */
    sectionId: string;
    /** Columns of the section's grid. */
    cols: number;
    title: string;
    broken: Broken | null;
    entry: RegisteredWidget | undefined;
    bound: BoundCapability[];
    formFactor: FormFactor;
    editable: boolean;
    selected: boolean;
    helpId: string;
    onselect: () => void;
    onkey: (e: KeyboardEvent) => void;
    onmove: (x: number, y: number) => void;
    /** Dropped on another section's grid at its cell x/y. */
    onmovesection: (sectionId: string, x: number, y: number) => void;
    onresize: (w: number, h: number) => void;
    onconfig: () => void;
    onremove: () => void;
  } = $props();

  type Drag = {
    mode: 'move' | 'resize';
    id: number;
    sx: number;
    sy: number;
    colW: number;
    rowH: number;
    /** Where the pointer grabbed the tile, from its top left corner (px). */
    ox: number;
    oy: number;
    /** The page's scroll position at the start (the page may scroll while dragging). */
    scrollY: number;
  };
  let el = $state<HTMLDivElement>();
  let drag: Drag | null = null;
  let ghost = $state<{ x: number; y: number; w: number; h: number } | null>(null);
  /** The grid of another section the tile is held over (marked with data-drop-over). */
  let over: HTMLElement | null = null;

  function setOver(g: HTMLElement | null) {
    if (g === over) return;
    over?.removeAttribute('data-drop-over');
    over = g;
    over?.setAttribute('data-drop-over', '');
  }

  const autoScroll = createAutoScroll();
  // A tile removed mid-drag must not leave the page scrolling.
  onDestroy(() => autoScroll.stop());

  /**
   * The grid of another section under the pointer, if any: anywhere over
   * that section counts (also the empty space below a short section beside
   * a tall one).
   */
  function otherGrid(e: PointerEvent): HTMLElement | null {
    const sec = document.elementFromPoint?.(e.clientX, e.clientY)?.closest<HTMLElement>('[data-esection]') ?? null;
    if (!sec || sec.dataset.esection === sectionId) return null;
    return sec.querySelector<HTMLElement>('[data-section-grid]');
  }

  /** Size of one grid step (cell plus gap) of the section grid the tile is in. */
  function cell(): { colW: number; rowH: number } {
    const grid = el?.parentElement;
    if (!grid || !el) return { colW: 1, rowH: 1 };
    const cs = getComputedStyle(grid);
    const colGap = parseFloat(cs.columnGap) || 0;
    const rowGap = parseFloat(cs.rowGap) || 0;
    const colW = (grid.clientWidth + colGap) / cols || 1;
    const rowH = (el.offsetHeight + rowGap) / widget.h || 1;
    return { colW, rowH };
  }

  function start(e: PointerEvent, mode: Drag['mode']) {
    if (!editable || e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
    el?.focus();
    onselect();
    const r = el?.getBoundingClientRect();
    drag = {
      mode,
      id: e.pointerId,
      sx: e.clientX,
      sy: e.clientY,
      ox: e.clientX - (r?.left ?? 0),
      oy: e.clientY - (r?.top ?? 0),
      scrollY: window.scrollY,
      ...cell()
    };
  }

  function track(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    autoScroll.update(e.clientY);
    const dx = Math.round((e.clientX - drag.sx) / drag.colW);
    const dy = Math.round((e.clientY + window.scrollY - drag.scrollY - drag.sy) / drag.rowH);
    if (drag.mode === 'move') {
      setOver(otherGrid(e));
      ghost = over ? null : { x: Math.min(Math.max(0, widget.x + dx), cols - widget.w), y: Math.max(0, widget.y + dy), w: widget.w, h: widget.h };
    } else {
      ghost = { x: widget.x, y: widget.y, w: Math.min(Math.max(1, widget.w + dx), cols - widget.x), h: Math.max(1, widget.h + dy) };
    }
  }

  function end(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const g = ghost;
    const d = drag;
    const mode = drag.mode;
    drag = null;
    ghost = null;
    autoScroll.stop();
    const target = mode === 'move' ? otherGrid(e) : null;
    setOver(null);
    if (target) {
      // The cell of the target grid under the tile's top left corner; a row
      // below its content (dropped in the empty space under it) becomes the
      // first free row.
      const r = target.getBoundingClientRect();
      const tcols = Number(target.dataset.cols) || 1;
      const rows = Number(target.dataset.rows) || 0;
      const colGap = parseFloat(getComputedStyle(target).columnGap) || 0;
      const colW = (target.clientWidth + colGap) / tcols || 1;
      const x = Math.round((e.clientX - d.ox - r.left) / colW);
      const y = Math.round((e.clientY - d.oy - r.top) / d.rowH);
      onmovesection(target.dataset.sectionGrid!, Number.isFinite(x) ? x : 0, Math.min(rows, Number.isFinite(y) ? y : 0));
      return;
    }
    if (!g) return;
    if (mode === 'move' && (g.x !== widget.x || g.y !== widget.y)) onmove(g.x, g.y);
    if (mode === 'resize' && (g.w !== widget.w || g.h !== widget.h)) onresize(g.w, g.h);
  }

  function cancel() {
    drag = null;
    ghost = null;
    setOver(null);
    autoScroll.stop();
  }

  const label = $derived(t('editor.tile_label', { title, x: widget.x + 1, y: widget.y + 1, w: widget.w, h: widget.h }));
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  bind:this={el}
  class="etile"
  class:selected
  class:broken={!!broken && broken !== 'loading'}
  class:editable
  role="group"
  aria-roledescription={t('editor.tile')}
  aria-label={label}
  aria-describedby={editable ? helpId : undefined}
  tabindex={editable ? 0 : -1}
  data-edit-tile={widget.id}
  style:grid-area="{widget.y + 1} / {widget.x + 1} / span {widget.h} / span {widget.w}"
  onfocus={onselect}
  onkeydown={(e) => {
    if (e.target === e.currentTarget) onkey(e);
  }}
  onpointerdown={(e) => start(e, 'move')}
  onpointermove={track}
  onpointerup={end}
  onpointercancel={cancel}
>
  {#if broken === 'loading'}
    <p class="notice meta" role="status">{t('editor.broken.loading', { type: widget.type })}</p>
  {:else if broken}
    <div class="notice" role="note">
      <Icon path={mdiAlert} size="1.2em" />
      <div>
        <strong>{broken === 'unknown_type' ? t('editor.broken.unknown_type', { type: widget.type }) : t('editor.broken.unknown_ref')}</strong>
        <span class="meta">{t('editor.broken.hint')}</span>
      </div>
    </div>
  {:else if entry}
    <div class="preview" inert>
      <TileFrame widget={widget} {entry} {bound} {formFactor} onDetails={() => {}} />
    </div>
  {/if}

  {#if editable}
    <div class="tools">
      <button
        type="button"
        class="tool"
        aria-label={t('editor.settings_of', { title })}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={onconfig}><Icon path={mdiCog} size="1.1em" /></button
      >
      <button
        type="button"
        class="tool"
        aria-label={t('editor.remove_widget', { title })}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={onremove}><Icon path={mdiClose} size="1.1em" /></button
      >
    </div>
    <button
      type="button"
      class="handle"
      tabindex="-1"
      aria-label={t('editor.resize', { title })}
      onpointerdown={(e) => start(e, 'resize')}
      onpointermove={track}
      onpointerup={end}
      onpointercancel={cancel}><Icon path={mdiResizeBottomRight} size="1.1em" /></button
    >
  {/if}
</div>
{#if ghost}
  <div class="ghost" aria-hidden="true" style:grid-area="{ghost.y + 1} / {ghost.x + 1} / span {ghost.h} / span {ghost.w}"></div>
{/if}

<style>
  .etile {
    position: relative;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border-radius: var(--radius-l);
    outline: 1px dashed var(--color-border);
    outline-offset: 0;
  }
  .etile.editable {
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .etile.selected {
    outline: 2px solid var(--color-accent);
  }
  .etile:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .etile.broken {
    outline: 2px dashed var(--color-problem);
    background: var(--color-surface-raised);
  }
  .preview {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .preview > :global(.frame) {
    flex: 1;
  }
  .notice {
    flex: 1;
    display: flex;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    color: var(--color-problem);
    overflow: hidden;
    font-size: var(--font-size-s);
  }
  .notice div {
    display: grid;
    gap: var(--space-1);
    min-width: 0;
  }
  .notice .meta {
    color: var(--color-text-muted);
  }
  .tools {
    position: absolute;
    top: var(--space-1);
    right: var(--space-1);
    display: none;
    gap: var(--space-1);
  }
  .etile:hover .tools,
  .etile:focus-within .tools,
  .etile.selected .tools {
    display: flex;
  }
  .tool,
  .handle {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 2rem;
    min-height: 2rem;
    padding: 0;
    border-radius: var(--radius-m);
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border);
    box-shadow: var(--shadow-1);
  }
  .handle {
    position: absolute;
    right: 0;
    bottom: 0;
    cursor: nwse-resize;
    touch-action: none;
  }
  .ghost {
    border-radius: var(--radius-l);
    border: 2px dashed var(--color-accent);
    background: color-mix(in srgb, var(--color-accent) 12%, transparent);
    pointer-events: none;
    z-index: 1;
  }
</style>
