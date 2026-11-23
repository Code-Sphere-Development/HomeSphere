<script lang="ts">
  import { mdiChevronRight } from '@mdi/js';
  import type { HubNode } from '$lib/admin-nav';
  import Icon from '../Icon.svelte';

  /** The entries of a hub list in their fixed order: symbol, name, one line of description, a chevron; each opens its page or list. */
  let { items, label }: { items: HubNode[]; label: string } = $props();
</script>

<ul class="list" aria-label={label}>
  {#each items as it (it.id)}
    <li>
      <a href={it.href}>
        <span class="sym"><Icon path={it.icon} size="1.2rem" /></span>
        <span class="text">
          <span class="name">{it.label}</span>
          {#if it.description}<span class="desc">{it.description}</span>{/if}
        </span>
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
  .desc {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
</style>
