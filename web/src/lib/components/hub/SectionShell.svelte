<script lang="ts">
  import type { Snippet } from 'svelte';
  import { mdiChevronLeft } from '@mdi/js';
  import { currentHubItem, type HubGroup } from '$lib/admin-nav';
  import type { FormFactor } from '$lib/formfactor';
  import Icon from '../Icon.svelte';
  import SectionList from './SectionList.svelte';

  /**
   * The frame of a hub made of pages (Verwaltung, Einstellungen): every
   * entry is its own page. Desktop: the grouped list of pages as a second
   * column beside the page. Tablet/phone: the hub page shows the list, a
   * page shows a link back to it. The hub page itself (rootHref) is not
   * framed; it shows the list or opens the first page.
   */
  let {
    title,
    rootHref,
    navLabel,
    groups,
    path,
    formFactor,
    children
  }: {
    title: string;
    rootHref: string;
    navLabel: string;
    groups: HubGroup[];
    path: string;
    formFactor: FormFactor;
    children: Snippet;
  } = $props();

  const current = $derived(currentHubItem(groups, path));
</script>

{#if !current}
  {@render children()}
{:else if formFactor === 'desktop'}
  <div class="frame">
    <nav class="column" aria-label={navLabel}>
      <p class="hub">{title}</p>
      <SectionList {groups} {current} dense />
    </nav>
    <div class="page">{@render children()}</div>
  </div>
{:else}
  <a class="back" href={rootHref}><Icon path={mdiChevronLeft} size="1.25rem" />{title}</a>
  {@render children()}
{/if}

<style>
  .frame {
    display: grid;
    grid-template-columns: 14.5rem minmax(0, 1fr);
    gap: var(--space-6);
    align-items: start;
  }
  .page {
    min-width: 0;
  }
  /* Sticky beside the page; a long list scrolls on its own. */
  .column {
    position: sticky;
    top: var(--space-5);
    max-height: calc(100dvh - 2 * var(--space-5));
    overflow-y: auto;
    overscroll-behavior: contain;
    padding-right: var(--space-1);
  }
  .hub {
    margin: 0 0 var(--space-3);
    padding: 0 var(--space-2);
    min-height: var(--control-height);
    display: flex;
    align-items: center;
    font-size: var(--font-size-l);
    font-weight: 650;
    letter-spacing: -0.01em;
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    min-height: 2.25rem;
    margin: 0 0 var(--space-1) calc(-1 * var(--space-1));
    padding-right: var(--space-2);
    color: var(--color-accent);
    font-weight: 600;
    text-decoration: none;
  }
</style>
