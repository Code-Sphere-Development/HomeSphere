<script lang="ts">
  import type { Snippet } from 'svelte';
  import { t } from '$lib/i18n';
  import { provideSectionRoom, type SectionRoom } from '$lib/widgets/room-name';

  /**
   * A section of the grid: a slim heading (a button when it can be folded)
   * and the tiles on a grid of `cols` columns (its width on the dashboard)
   * with fixed row height.
   */
  let {
    id,
    title,
    cols,
    collapsible,
    collapsed,
    ontoggle,
    room = null,
    action,
    children
  }: {
    id: string;
    title: string;
    cols: number;
    collapsible: boolean;
    collapsed: boolean;
    ontoggle: () => void;
    /** The room this section stands for (its area and heading): tiles inside leave the room out of their names. */
    room?: SectionRoom | null;
    /** A button at the right end of the heading ("Aus" of the Beleuchtung dashboard). */
    action?: Snippet;
    children: Snippet;
  } = $props();

  provideSectionRoom(() => room);
  const bodyId = $derived(`section-${id}`);
</script>

<section class="section" style:grid-column="span {cols}">
  {#if title}
  <div class="head" class:with-action={!!action}>
    {#if collapsible}
      <h2>
        <button
          type="button"
          class="toggle"
          aria-expanded={!collapsed}
          aria-controls={bodyId}
          aria-label={t(collapsed ? 'dashboard.expand' : 'dashboard.collapse', { title })}
          onclick={ontoggle}
        >
          <span class="chevron" class:collapsed aria-hidden="true"></span>
          <span>{title}</span>
        </button>
      </h2>
    {:else}
      <h2><span class="plain">{title}</span></h2>
    {/if}
    {#if action}{@render action()}{/if}
  </div>
  {/if}
  {#if !collapsed}
    <div class="grid" id={bodyId} style:--cols={cols}>
      {@render children()}
    </div>
  {/if}
</section>

<style>
  .section {
    min-width: 0;
  }
  .head {
    margin: 0 0 var(--space-2);
  }
  /* Heading and button on one line: a long room name wraps, the button stays at the right. */
  .head.with-action {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .head.with-action h2 {
    flex: 1 1 auto;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .toggle {
    all: unset;
    box-sizing: border-box;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.75rem;
    padding: 0 var(--space-2) 0 0;
    cursor: pointer;
    border-radius: var(--radius-s);
  }
  .toggle:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .plain {
    display: inline-block;
    padding: var(--space-1) 0;
  }
  .chevron {
    width: 0.45rem;
    height: 0.45rem;
    border-right: 2px solid currentColor;
    border-bottom: 2px solid currentColor;
    transform: translateY(-2px) rotate(45deg);
    transition: transform 0.15s;
  }
  .chevron.collapsed {
    transform: rotate(-45deg);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    grid-auto-rows: var(--tile-row);
    gap: var(--tile-gap);
  }
</style>
