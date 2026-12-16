<script lang="ts">
  import { mdiPuzzleOutline } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import type { BoundCapability } from '$lib/widgets/contract';
  import { provideSectionRoom, type SectionRoom } from '$lib/widgets/room-name';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Icon from '../Icon.svelte';
  import TileFrame from '../dashboard/TileFrame.svelte';
  import type { Draft } from './adder';

  /**
   * The live preview of the "add widget" dialog: the real widget with the
   * current states, in the chosen type, shape and size, on a canvas like the
   * dashboard's. It only shows: the widget's host sends no command, opens no
   * details and plays no stream (TileFrame `preview`), pointer and keyboard
   * events never reach it (`inert`), and for assistive technology it is one
   * labelled image. The widget is as big as it would be on the grid and is
   * scaled down to fit the frame. Widgets that come from a plugin or a
   * package run foreign code: they are not started here ("preview after
   * adding").
   */
  let {
    entry,
    draft,
    bound,
    formFactor,
    label,
    room = null,
    background = ''
  }: {
    entry: RegisteredWidget;
    draft: Draft;
    bound: BoundCapability[];
    formFactor: FormFactor;
    /** Names the image for screen readers. */
    label: string;
    /** The room of the section it is added to (names inside a room section lose the room). */
    room?: SectionRoom | null;
    /** CSS background of the dashboard; empty: the page colour. */
    background?: string;
  } = $props();

  // The section context widgets read the room from; the target section can change while the dialog is open.
  provideSectionRoom(() => room);

  const foreign = $derived(entry.element !== undefined || entry.sandbox !== undefined);
  const widget = $derived({ id: 'preview', ...draft.ref, type: draft.type, w: draft.w, h: draft.h, x: 0, y: 0, ...(draft.config ? { config: draft.config } : {}) });

  let stage = $state<HTMLDivElement>();
  let content = $state<HTMLDivElement>();
  let scale = $state(1);
  let natural = $state({ w: 0, h: 0 });

  /** The widget at its grid size must fit the frame: scaled down when it does not (never up). */
  function fit() {
    if (!stage || !content) return;
    const w = content.offsetWidth;
    const h = content.offsetHeight;
    natural = { w, h };
    const cs = getComputedStyle(stage);
    const availW = stage.clientWidth - parseFloat(cs.paddingLeft || '0') - parseFloat(cs.paddingRight || '0');
    const maxH = parseFloat(cs.getPropertyValue('--pv-max-h')) || 320;
    scale = w > 0 && h > 0 && availW > 0 ? Math.min(1, availW / w, maxH / h) : 1;
  }
  $effect(() => {
    void draft;
    void entry;
    if (!stage || !content) return;
    fit();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(fit);
    ro.observe(stage);
    ro.observe(content);
    return () => ro.disconnect();
  });
</script>

<div class="stage" bind:this={stage} style:background={background || undefined}>
  {#if foreign}
    <p class="foreign" role="status">
      <Icon path={mdiPuzzleOutline} size="1.6em" />
      <span>{t('addwidget.preview_later')}</span>
    </p>
  {:else}
    <div class="frame" role="img" aria-label={label} style:width={natural.w ? `${natural.w * scale}px` : undefined} style:height={natural.h ? `${natural.h * scale}px` : undefined}>
      <div class="scaled" bind:this={content} inert style:transform={scale < 1 ? `scale(${scale})` : undefined}>
        <div class="grid" style:--w={draft.w} style:--h={draft.h}>
          <TileFrame {widget} {entry} {bound} {formFactor} preview onDetails={() => {}} />
        </div>
      </div>
    </div>
  {/if}
</div>

<style>
  .stage {
    --pv-max-h: 320;
    display: grid;
    place-items: center;
    min-height: 9rem;
    padding: var(--space-4);
    border-radius: var(--radius-l);
    background: var(--color-bg);
    box-shadow: inset 0 0 0 1px var(--color-border);
    overflow: hidden;
    /* Like the dashboard page on a background: tiles are half-transparent cards. */
    --dash-card-mix: 68%;
  }
  .frame {
    position: relative;
    max-width: 100%;
  }
  .scaled {
    transform-origin: 0 0;
    width: max-content;
    pointer-events: none;
    user-select: none;
  }
  /* The widget at its grid size: w columns and h rows of one cell each, as on the dashboard. */
  .grid {
    display: grid;
    grid-template-columns: repeat(var(--w), 5.25rem);
    grid-auto-rows: var(--tile-row);
    gap: var(--tile-gap);
  }
  .foreign {
    display: grid;
    justify-items: center;
    gap: var(--space-2);
    margin: 0;
    max-width: 22rem;
    text-align: center;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
</style>
