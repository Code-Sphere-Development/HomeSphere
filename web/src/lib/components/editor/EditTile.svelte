<script lang="ts">
  import { mdiAlert, mdiClose, mdiCog, mdiResizeBottomRight } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import type { WidgetV2 } from '$lib/layout';
  import type { BoundCapability } from '$lib/widgets/contract';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Icon from '../Icon.svelte';
  import TileFrame from '../dashboard/TileFrame.svelte';
  import type { Broken } from './ops';

  /**
   * One tile in edit mode: a non-interactive preview of the widget (or the
   * reason it is broken) with handles. Dragging uses Pointer Events (mouse,
   * pen and touch) and shows a ghost snapped to the grid; the change is only
   * reported when the pointer is released. Keyboard editing is handled by
   * the editor through `onkey`.
   */
  let {
    widget,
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
    onresize,
    onconfig,
    onremove
  }: {
    widget: WidgetV2 & { x: number; y: number };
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
    onresize: (w: number, h: number) => void;
    onconfig: () => void;
    onremove: () => void;
  } = $props();

  type Drag = { mode: 'move' | 'resize'; id: number; sx: number; sy: number; colW: number; rowH: number };
  let el = $state<HTMLDivElement>();
  let drag: Drag | null = null;
  let ghost = $state<{ x: number; y: number; w: number; h: number } | null>(null);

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
    drag = { mode, id: e.pointerId, sx: e.clientX, sy: e.clientY, ...cell() };
  }

  function track(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = Math.round((e.clientX - drag.sx) / drag.colW);
    const dy = Math.round((e.clientY - drag.sy) / drag.rowH);
    if (drag.mode === 'move') {
      ghost = { x: Math.min(Math.max(0, widget.x + dx), cols - widget.w), y: Math.max(0, widget.y + dy), w: widget.w, h: widget.h };
    } else {
      ghost = { x: widget.x, y: widget.y, w: Math.min(Math.max(1, widget.w + dx), cols - widget.x), h: Math.max(1, widget.h + dy) };
    }
  }

  function end(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const g = ghost;
    const mode = drag.mode;
    drag = null;
    ghost = null;
    if (!g) return;
    if (mode === 'move' && (g.x !== widget.x || g.y !== widget.y)) onmove(g.x, g.y);
    if (mode === 'resize' && (g.w !== widget.w || g.h !== widget.h)) onresize(g.w, g.h);
  }

  function cancel() {
    drag = null;
    ghost = null;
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
