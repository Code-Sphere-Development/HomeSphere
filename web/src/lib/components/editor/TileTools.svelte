<script lang="ts">
  import { mdiArrowLeft, mdiArrowRight, mdiCog, mdiContentCopy, mdiDelete, mdiDragVariant } from '@mdi/js';
  import { t } from '$lib/i18n';
  import Icon from '../Icon.svelte';

  /**
   * The small floating toolbar of a selected element in edit mode (drag
   * handle, settings, duplicate, delete): shared by the tiles of the grid
   * and the chips of the subheader. The parent decides when it shows (its
   * own rules for `.tools`); this component draws and places it.
   * `onleft`/`onright` add "one place left/right" buttons (the chips: there
   * is no grid to move on, and a long press is not for everybody).
   */
  let {
    title,
    low = false,
    below = false,
    ongrip,
    onconfig,
    onduplicate = () => {},
    onremove,
    canDuplicate = true,
    onleft,
    onright,
    leftDisabled = false,
    rightDisabled = false,
    gripMove,
    gripUp,
    gripCancel
  }: {
    title: string;
    /** Inside the element's top edge (the element is in the first row, something sits above it). */
    low?: boolean;
    /** Below the element instead of above it. */
    below?: boolean;
    /** The drag handle was pressed: starts moving at once. */
    ongrip: (e: PointerEvent) => void;
    onconfig: () => void;
    onduplicate?: () => void;
    onremove: () => void;
    canDuplicate?: boolean;
    onleft?: () => void;
    onright?: () => void;
    leftDisabled?: boolean;
    rightDisabled?: boolean;
    gripMove: (e: PointerEvent) => void;
    gripUp: (e: PointerEvent) => void;
    gripCancel: (e: PointerEvent) => void;
  } = $props();

  let bar = $state<HTMLDivElement>();
  let shift = 0;
  // Centred on its element, the toolbar can reach past the screen's edge (a narrow chip at the
  // side of a phone): whenever it shows (its size changes from nothing), it is pushed back in.
  $effect(() => {
    const el = bar;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (el.offsetWidth === 0) return;
      const r = el.getBoundingClientRect();
      const left = r.left - shift;
      const right = r.right - shift;
      const room = document.documentElement.clientWidth;
      const margin = 8;
      shift = left < margin ? margin - left : right > room - margin ? room - margin - right : 0;
      el.style.setProperty('--shift', `${shift}px`);
    });
    ro.observe(el);
    return () => ro.disconnect();
  });
</script>

<div bind:this={bar} class="tools" class:low class:below role="toolbar" aria-label={t('editor.tile_tools', { title })}>
  <button
    type="button"
    class="tool grip"
    tabindex="-1"
    aria-label={t('editor.drag_handle', { title })}
    title={t('editor.drag_handle', { title })}
    onpointerdown={ongrip}
    onpointermove={gripMove}
    onpointerup={gripUp}
    onpointercancel={gripCancel}><Icon path={mdiDragVariant} size="1.2em" /></button
  >
  {#if onleft}
    <button
      type="button"
      class="tool"
      data-move="-1"
      disabled={leftDisabled}
      aria-label={t('editor.subheader.left', { title })}
      title={t('editor.subheader.left', { title })}
      onpointerdown={(e) => e.stopPropagation()}
      onclick={onleft}><Icon path={mdiArrowLeft} size="1.1em" /></button
    >
  {/if}
  {#if onright}
    <button
      type="button"
      class="tool"
      data-move="1"
      disabled={rightDisabled}
      aria-label={t('editor.subheader.right', { title })}
      title={t('editor.subheader.right', { title })}
      onpointerdown={(e) => e.stopPropagation()}
      onclick={onright}><Icon path={mdiArrowRight} size="1.1em" /></button
    >
  {/if}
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
    disabled={!canDuplicate}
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

<style>
  /* Floats above the element (inside it on the first row, where something sits above); the parent switches `display`. */
  .tools {
    position: absolute;
    left: 50%;
    bottom: calc(100% + 6px);
    transform: translateX(calc(-50% + var(--shift, 0px)));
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
  .tools.below {
    bottom: auto;
    top: calc(100% + 6px);
  }
  .tool {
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
  /* Touch: targets of at least 44 px. */
  @media (pointer: coarse) {
    .tool {
      width: 2.75rem;
      height: 2.75rem;
    }
  }
  .tool:hover:not(:disabled) {
    background: var(--color-accent-soft);
  }
  .tool:disabled {
    opacity: 0.4;
  }
  .tool.danger {
    color: var(--color-problem);
  }
  .grip {
    cursor: grab;
    touch-action: none;
    color: var(--color-text-muted);
  }
</style>
