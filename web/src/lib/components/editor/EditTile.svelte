<script lang="ts">
  import { onDestroy } from 'svelte';
  import { mdiAlert, mdiCog, mdiContentCopy, mdiDelete, mdiDragVariant, mdiResizeBottomRight } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import type { SizeLimits, WidgetV2 } from '$lib/layout';
  import type { BoundCapability } from '$lib/widgets/contract';
  import { configuredTypes, ofTypes } from '$lib/widgets/display-types';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Icon from '../Icon.svelte';
  import TileFrame from '../dashboard/TileFrame.svelte';
  import { visibleIfOf } from '$lib/visibility';
  import { createAutoScroll } from './autoscroll';
  import { cellAfterDrag, cellInGrid, HOLD_MS, holdDecision, snapSize } from './grid';
  import type { Broken } from './ops';

  /**
   * One tile in edit mode: a non-interactive preview of the widget (or the
   * reason it is broken) with a floating mini toolbar (drag handle,
   * settings, duplicate, delete) and a corner handle to resize.
   *
   * Dragging uses Pointer Events (mouse, pen and touch). The tile follows
   * the pointer while the editor shows the live result (`onpreview`: the
   * cell the tile would take, the tiles in the way pushed aside, a
   * placeholder at the target); the layout only changes when the pointer is
   * released (`onmove`, or `onmovesection` on the grid of another section,
   * `[data-section-grid]`). On touch screens the tile body starts dragging
   * after a long press (a swipe still scrolls the page); the handle of the
   * mini toolbar drags at once. Resizing snaps to the sizes the widget type
   * allows. Keyboard editing is handled by the editor through `onkey`.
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
    limits,
    helpId,
    onselect,
    onkey,
    onpreview = () => {},
    onresizepreview = () => {},
    onmove,
    onmovesection,
    onresize,
    onconfig,
    onduplicate = () => {},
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
    /** The sizes the widget type allows (resizing snaps to them). */
    limits: SizeLimits;
    helpId: string;
    onselect: () => void;
    onkey: (e: KeyboardEvent) => void;
    /** Live preview while dragging: the cell held over (null: the drag ended). */
    onpreview?: (target: { sectionId: string; x: number; y: number } | null) => void;
    /** Live preview while resizing: the snapped size (null: the drag ended). */
    onresizepreview?: (size: { w: number; h: number } | null) => void;
    onmove: (x: number, y: number) => void;
    /** Dropped on another section's grid at its cell x/y. */
    onmovesection: (sectionId: string, x: number, y: number) => void;
    onresize: (w: number, h: number) => void;
    onconfig: () => void;
    onduplicate?: () => void;
    onremove: () => void;
  } = $props();

  type Mode = 'move' | 'resize';
  type Drag = {
    mode: Mode;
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
    /** The tile's cells at the start: the shown tile changes while a resize preview runs, so a drag measures from these. */
    w: number;
    h: number;
    x: number;
  };
  let el = $state<HTMLDivElement>();
  let drag: Drag | null = null;
  /** Floating offset (px) of the tile being moved; null when no move is on. */
  let floating = $state<{ x: number; y: number } | null>(null);
  let resizing = $state(false);
  /** The last cell/size the pointer was over (what dropping now would do). */
  let lastCell: { x: number; y: number } | null = null;
  let lastSize: { w: number; h: number } | null = null;
  /** The grid of another section the tile is held over (marked with data-drop-over). */
  let over: HTMLElement | null = null;
  /** Touch: a press waiting to become a drag (long press). */
  let hold: { id: number; sx: number; sy: number; started: number; timer: ReturnType<typeof setTimeout> } | null = null;
  let skipFlip = false;

  function setOver(g: HTMLElement | null) {
    if (g === over) return;
    over?.removeAttribute('data-drop-over');
    over = g;
    over?.setAttribute('data-drop-over', '');
  }

  const autoScroll = createAutoScroll();

  // A dragging finger must not scroll the page: touch-action cannot change
  // mid-gesture, so the touchmove is cancelled while a drag is on.
  const blockScroll = (e: TouchEvent) => {
    if (e.cancelable) e.preventDefault();
  };

  function clearHold() {
    if (hold) clearTimeout(hold.timer);
    hold = null;
  }

  // A tile removed mid-drag must not leave the page scrolling.
  onDestroy(() => {
    autoScroll.stop();
    clearHold();
    window.removeEventListener('touchmove', blockScroll);
  });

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

  function begin(e: PointerEvent, mode: Mode, target: HTMLElement) {
    target.setPointerCapture?.(e.pointerId);
    const r = el?.getBoundingClientRect();
    drag = {
      mode,
      id: e.pointerId,
      sx: e.clientX,
      sy: e.clientY,
      ox: e.clientX - (r?.left ?? 0),
      oy: e.clientY - (r?.top ?? 0),
      scrollY: window.scrollY,
      w: widget.w,
      h: widget.h,
      x: widget.x,
      ...cell()
    };
    lastCell = null;
    lastSize = null;
    floating = mode === 'move' ? { x: 0, y: 0 } : null;
    resizing = mode === 'resize';
    window.addEventListener('touchmove', blockScroll, { passive: false });
  }

  /** `grip`: the handle of the mini toolbar or the resize corner: drags at once, also by touch. */
  function start(e: PointerEvent, mode: Mode, grip = false) {
    if (!editable || e.button !== 0) return;
    e.stopPropagation();
    el?.focus({ preventScroll: true });
    onselect();
    const target = e.currentTarget as HTMLElement;
    if (e.pointerType === 'touch' && !grip) {
      // A press on the tile body: resting drags, a swipe scrolls the page.
      clearHold();
      hold = {
        id: e.pointerId,
        sx: e.clientX,
        sy: e.clientY,
        started: Date.now(),
        timer: setTimeout(() => {
          if (!hold) return;
          hold = null;
          navigator.vibrate?.(12);
          begin(e, mode, target);
        }, HOLD_MS)
      };
      return;
    }
    e.preventDefault();
    begin(e, mode, target);
  }

  /** The cell of another section's grid under the tile's top left corner. */
  function dropTarget(grid: HTMLElement, e: PointerEvent, d: Drag) {
    const r = grid.getBoundingClientRect();
    const tcols = Number(grid.dataset.cols) || 1;
    const rows = Number(grid.dataset.rows) || 0;
    const colGap = parseFloat(getComputedStyle(grid).columnGap) || 0;
    const colW = (grid.clientWidth + colGap) / tcols || 1;
    const c = cellInGrid({ x: e.clientX, y: e.clientY }, { x: d.ox, y: d.oy }, r, { colW, rowH: d.rowH }, rows);
    return { sectionId: grid.dataset.sectionGrid!, ...c };
  }

  function track(e: PointerEvent) {
    if (hold && e.pointerId === hold.id) {
      if (holdDecision(Date.now() - hold.started, Math.hypot(e.clientX - hold.sx, e.clientY - hold.sy)) === 'scroll') clearHold();
      return;
    }
    if (!drag || e.pointerId !== drag.id) return;
    autoScroll.update(e.clientY);
    const scrolled = window.scrollY - drag.scrollY;
    const dxPx = e.clientX - drag.sx;
    if (drag.mode === 'move') {
      floating = { x: dxPx, y: e.clientY - drag.sy + scrolled };
      const grid = otherGrid(e);
      setOver(grid);
      if (grid) {
        lastCell = null;
        onpreview(dropTarget(grid, e, drag));
      } else {
        lastCell = cellAfterDrag(widget, dxPx, e.clientY - drag.sy, scrolled, drag, cols);
        onpreview({ sectionId, ...lastCell });
      }
    } else {
      const dyPx = e.clientY - drag.sy + scrolled;
      lastSize = snapSize(drag.w + Math.round(dxPx / drag.colW), drag.h + Math.round(dyPx / drag.rowH), drag.x, cols, limits);
      onresizepreview(lastSize);
    }
  }

  function finish() {
    drag = null;
    floating = null;
    resizing = false;
    lastCell = null;
    lastSize = null;
    autoScroll.stop();
    setOver(null);
    window.removeEventListener('touchmove', blockScroll);
    onpreview(null);
    onresizepreview(null);
  }

  function end(e: PointerEvent) {
    if (hold && e.pointerId === hold.id) {
      clearHold();
      return;
    }
    if (!drag || e.pointerId !== drag.id) return;
    const d = drag;
    const cellNow = lastCell;
    const sizeNow = lastSize;
    const grid = d.mode === 'move' ? otherGrid(e) : null;
    const to = grid ? dropTarget(grid, e, d) : null;
    finish();
    skipFlip = true;
    if (to) {
      onmovesection(to.sectionId, to.x, to.y);
      return;
    }
    if (d.mode === 'move' && cellNow && (cellNow.x !== widget.x || cellNow.y !== widget.y)) onmove(cellNow.x, cellNow.y);
    if (d.mode === 'resize' && sizeNow && (sizeNow.w !== d.w || sizeNow.h !== d.h)) onresize(sizeNow.w, sizeNow.h);
  }

  function cancel() {
    clearHold();
    if (drag) finish();
  }

  // Tiles pushed aside (and the dragged one after the drop) glide to their new cells (FLIP).
  // The cell is compared and the position read from the layout (offsetLeft/Top ignore the running
  // animation's transform): the preview hands over a new `widget` object on every pointer move, and
  // measuring the transformed box then fed the animation back into itself, so the tile flew off.
  let lastBox: { x: number; y: number } | null = null;
  let lastCellKey = '';
  $effect(() => {
    const key = `${widget.x},${widget.y},${widget.w},${widget.h},${cols}`;
    if (!el) return;
    if (key === lastCellKey) {
      skipFlip = false;
      return;
    }
    lastCellKey = key;
    const box = { x: el.offsetLeft, y: el.offsetTop };
    if (lastBox && !drag && !skipFlip) {
      const dx = lastBox.x - box.x;
      const dy = lastBox.y - box.y;
      if (Math.abs(dx) > 1 || Math.abs(dy) > 1) {
        el.animate?.([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], { duration: 170, easing: 'cubic-bezier(.2,.7,.3,1)' });
      }
    }
    skipFlip = false;
    lastBox = box;
  });

  const conditional = $derived(!!visibleIfOf(widget));
  const label = $derived(t('editor.tile_label', { title, x: widget.x + 1, y: widget.y + 1, w: widget.w, h: widget.h }));

  /** A device widget listing display types (device_values) whose device has none of them for the viewer: the card would be empty. */
  const noValues = $derived(
    !!entry && entry.spec.binding === 'device' && !!entry.spec.displayTypes &&
      ofTypes(bound, configuredTypes(widget.config, entry.spec.displayTypes)).length === 0
  );
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  bind:this={el}
  class="etile"
  class:selected
  class:lifted={floating !== null}
  class:resizing
  class:broken={!!broken && broken !== 'loading'}
  class:editable
  class:conditional
  role="group"
  aria-roledescription={t('editor.tile')}
  aria-label={label}
  aria-describedby={editable ? helpId : undefined}
  tabindex={editable ? 0 : -1}
  data-edit-tile={widget.id}
  style:grid-area="{widget.y + 1} / {widget.x + 1} / span {widget.h} / span {widget.w}"
  style:transform={floating ? `translate(${floating.x}px, ${floating.y}px)` : undefined}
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
  {:else if noValues}
    <p class="notice meta" role="note">{t('editor.no_values')}</p>
  {:else if entry}
    <div class="preview" inert>
      <TileFrame widget={widget} {entry} {bound} {formFactor} onDetails={() => {}} />
    </div>
  {/if}

  {#if conditional}<span class="cond-badge" title={t('editor.visibility.badge_hint')}>{t('editor.visibility.badge')}</span>{/if}

  {#if editable}
    <div class="tools" class:low={widget.y === 0} role="toolbar" aria-label={t('editor.tile_tools', { title })}>
      <button
        type="button"
        class="tool grip"
        tabindex="-1"
        aria-label={t('editor.drag_handle', { title })}
        title={t('editor.drag_handle', { title })}
        onpointerdown={(e) => start(e, 'move', true)}
        onpointermove={track}
        onpointerup={end}
        onpointercancel={cancel}><Icon path={mdiDragVariant} size="1.2em" /></button
      >
      <button
        type="button"
        class="tool"
        aria-label={t('editor.settings_of', { title })}
        title={t('editor.settings_of', { title })}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={onconfig}><Icon path={mdiCog} size="1.1em" /></button
      >
      <button
        type="button"
        class="tool"
        aria-label={t('editor.duplicate_widget', { title })}
        title={t('editor.duplicate_widget', { title })}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={onduplicate}><Icon path={mdiContentCopy} size="1.05em" /></button
      >
      <button
        type="button"
        class="tool danger"
        aria-label={t('editor.remove_widget', { title })}
        title={t('editor.remove_widget', { title })}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={onremove}><Icon path={mdiDelete} size="1.1em" /></button
      >
    </div>
    <button
      type="button"
      class="handle"
      tabindex="-1"
      aria-label={t('editor.resize', { title })}
      title={t('editor.resize', { title })}
      onpointerdown={(e) => start(e, 'resize', true)}
      onpointermove={track}
      onpointerup={end}
      onpointercancel={cancel}><Icon path={mdiResizeBottomRight} size="1.2em" /></button
    >
    {#if resizing}<span class="size-badge" aria-hidden="true">{widget.w}×{widget.h}</span>{/if}
  {/if}
</div>

<style>
  .etile {
    position: relative;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border-radius: var(--radius-l);
    box-shadow: 0 0 0 1px var(--color-border), var(--shadow-1);
    transition: box-shadow 0.15s;
  }
  .etile.editable {
    cursor: grab;
    /* Touch: a swipe still scrolls the page; a long press drags (see grid.ts holdDecision). */
    touch-action: pan-y;
    user-select: none;
    -webkit-touch-callout: none;
  }
  .etile.selected {
    box-shadow: 0 0 0 2px var(--color-accent), 0 6px 18px rgb(0 0 0 / 0.12);
    z-index: 2;
  }
  .etile:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .etile.lifted {
    z-index: 30;
    cursor: grabbing;
    /* See-through: the neighbours and the drop placeholder below stay readable while the tile floats over them. */
    opacity: 0.55;
    box-shadow: 0 0 0 2px var(--color-accent), var(--shadow-2);
    transition: none;
  }
  .etile.broken {
    box-shadow: 0 0 0 2px var(--color-problem);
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
  /* The mini toolbar floats above the selected tile (inside it on the first row, where a section header sits above). */
  .tools {
    position: absolute;
    left: 50%;
    bottom: calc(100% + 6px);
    transform: translateX(-50%);
    display: none;
    gap: 2px;
    padding: 3px;
    border-radius: 999px;
    background: var(--color-surface-raised);
    box-shadow: 0 0 0 1px var(--color-border), var(--shadow-2);
    z-index: 3;
    max-width: calc(100vw - 2rem);
  }
  .tools.low {
    bottom: auto;
    top: 6px;
  }
  .etile:focus-within .tools,
  .etile.selected .tools {
    display: flex;
  }
  .etile.lifted .tools,
  .etile.resizing .tools {
    display: none;
  }
  @media (hover: hover) {
    .etile:hover .tools {
      display: flex;
    }
  }
  .tool,
  .handle {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 2.25rem;
    height: 2.25rem;
    min-width: 0;
    min-height: 0;
    padding: 0;
    border-radius: 999px;
    background: transparent;
    color: var(--color-text);
    border: 0;
    box-shadow: none;
  }
  .tool:hover {
    background: var(--color-accent-soft);
  }
  .tool.danger {
    color: var(--color-problem);
  }
  .grip {
    cursor: grab;
    touch-action: none;
    color: var(--color-text-muted);
  }
  .handle {
    position: absolute;
    right: -6px;
    bottom: -6px;
    width: 1.75rem;
    height: 1.75rem;
    display: none;
    cursor: nwse-resize;
    touch-action: none;
    background: var(--color-accent);
    color: var(--color-accent-text);
    box-shadow: var(--shadow-1);
    z-index: 3;
  }
  .etile.selected .handle,
  .etile:focus-within .handle,
  .etile.resizing .handle {
    display: inline-flex;
  }
  @media (hover: hover) {
    .etile:hover .handle {
      display: inline-flex;
    }
  }
  @media (pointer: coarse) {
    .handle {
      width: 2.25rem;
      height: 2.25rem;
      right: -8px;
      bottom: -8px;
    }
  }
  /* Conditional widgets (visible_if) show dimmed in the editor: on the dashboard they may be hidden. */
  .etile.conditional .preview {
    opacity: 0.5;
  }
  .cond-badge {
    position: absolute;
    left: var(--space-1);
    bottom: var(--space-1);
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--color-surface-raised);
    color: var(--color-text);
    box-shadow: 0 0 0 1px var(--color-border);
    font-size: var(--font-size-s);
    font-weight: 600;
    pointer-events: none;
    z-index: 3;
  }
  .size-badge {
    position: absolute;
    left: 50%;
    top: 50%;
    transform: translate(-50%, -50%);
    padding: 2px 10px;
    border-radius: 999px;
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-size: var(--font-size-s);
    font-weight: 600;
    pointer-events: none;
    z-index: 4;
  }
</style>
