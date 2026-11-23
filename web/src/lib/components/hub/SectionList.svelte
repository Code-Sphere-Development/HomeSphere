<script lang="ts">
  import { mdiChevronRight } from '@mdi/js';
  import type { HubGroup, HubItem } from '$lib/admin-nav';
  import Icon from '../Icon.svelte';

  /**
   * The pages of a hub by group, in their fixed order. dense: the section
   * column beside a page (name only, the current page marked); otherwise
   * the hub page on tablet/phone (rows with symbol, name and one line of
   * description, each opening its page).
   */
  let { groups, current = null, dense = false }: { groups: HubGroup[]; current?: HubItem | null; dense?: boolean } = $props();
</script>

<div class="list" class:dense>
  {#each groups as g (g.id)}
    <section aria-labelledby={g.label ? `hub-${g.id}` : undefined}>
      {#if g.label}<h2 class="section-label" id="hub-{g.id}">{g.label}</h2>{/if}
      <ul>
        {#each g.items as it, i (it.href)}
          {#if dense && it.parent && it.parent !== g.items[i - 1]?.parent}
            <li class="parent" aria-hidden="true">{it.parent}</li>
          {/if}
          <li>
            <a href={it.href} class:child={dense && !!it.parent} aria-current={it === current ? 'page' : undefined}>
              <span class="sym"><Icon path={it.icon} size={dense ? '1.05rem' : '1.2rem'} /></span>
              {#if dense}
                <span class="name">{it.label}</span>
              {:else}
                <span class="text">
                  <span class="name">{it.label}</span>
                  <span class="desc">{it.description}</span>
                </span>
                <Icon path={mdiChevronRight} size="1.2rem" />
              {/if}
            </a>
          </li>
        {/each}
      </ul>
    </section>
  {/each}
</div>

<style>
  .list {
    display: grid;
    gap: var(--space-5);
  }
  .list.dense {
    gap: var(--space-3);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  /* Hub page: one rounded list per group, rows divided by hairlines. */
  .list:not(.dense) ul {
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
    overflow: hidden;
  }
  .list:not(.dense) li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  a {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 3.5rem;
    padding: var(--space-2) var(--space-3);
    color: var(--color-text);
    text-decoration: none;
  }
  .list:not(.dense) a > :global(svg) {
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
  /* The column beside a page. */
  .dense .section-label {
    margin: 0 0 var(--space-1);
    padding: 0 var(--space-2);
  }
  .dense ul {
    display: grid;
    gap: 1px;
  }
  .dense a {
    min-height: 2rem;
    gap: var(--space-2);
    padding: 0 var(--space-2);
    border-radius: var(--radius-m);
    font-size: var(--font-size-s);
  }
  .dense .sym {
    width: auto;
    height: auto;
    background: none;
    color: var(--color-text-muted);
  }
  .dense .name {
    font-weight: 400;
  }
  .dense a:hover {
    background: color-mix(in srgb, var(--color-text) 5%, transparent);
  }
  .dense a[aria-current='page'] {
    background: var(--color-accent-soft);
  }
  .dense a[aria-current='page'] .name {
    font-weight: 600;
  }
  .dense a[aria-current='page'] .sym {
    color: var(--color-accent);
  }
  .dense a.child {
    padding-left: var(--space-5);
  }
  .parent {
    margin: var(--space-1) var(--space-2) 1px;
    font-size: var(--font-size-xs);
    color: var(--color-text-muted);
  }
</style>
