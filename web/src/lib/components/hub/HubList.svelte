<script lang="ts">
  import { mdiChevronRight } from '@mdi/js';
  import type { HubNode } from '$lib/admin-nav';
  import Icon from '../Icon.svelte';

  /** The entries of a hub list in their fixed order: symbol, name, one line of description, a counter in words (if any), a chevron; each opens its page or list. */
  let { items, label }: { items: HubNode[]; label: string } = $props();
</script>

<ul class="list" aria-label={label}>
  {#each items as it (it.id)}
    <li>
      <a href={it.href}>
        <span class="sym" class:tile={!!it.tone} style:--tile={it.tone ? `var(${it.tone})` : undefined}><Icon path={it.icon} size="1.2rem" /></span>
        <span class="text">
          <span class="name">{it.label}</span>
          {#if it.description}<span class="desc">{it.description}</span>{/if}
        </span>
        {#if it.badge}<span class="badge">{it.badge}</span>{/if}
        <Icon path={mdiChevronRight} size="1.2rem" />
      </a>
    </li>
  {/each}
</ul>

<style>
  /* One rounded list, rows divided by hairlines (like a settings app). */
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    max-width: 44rem;
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
    overflow: hidden;
  }
  li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  a {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 3.5rem;
    padding: var(--space-2) var(--space-3) var(--space-2) var(--space-4);
    color: var(--color-text);
    text-decoration: none;
  }
  a:hover {
    background: color-mix(in srgb, var(--color-text) 3%, transparent);
  }
  a > :global(svg) {
    margin-inline-start: auto;
    flex: none;
    color: var(--color-text-muted);
  }
  .sym {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 2.25rem;
    height: 2.25rem;
    border-radius: var(--radius-m);
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  /* A coloured tile per area (design only; states stay text and symbol). */
  .sym.tile {
    width: 2rem;
    height: 2rem;
    border-radius: 0.5rem;
    background: var(--tile);
    color: var(--color-tile-icon);
  }
  .text {
    min-width: 0;
    display: grid;
  }
  .name {
    font-weight: 600;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* A counter ("3 Updates"): words, not just a coloured dot. */
  .badge {
    flex: none;
    margin-inline-start: auto;
    padding: 2px var(--space-2);
    border-radius: 999px;
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-size: var(--font-size-xs);
    font-weight: 650;
    white-space: nowrap;
  }
  .badge + :global(svg) {
    margin-inline-start: 0;
  }
  .desc {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
</style>
