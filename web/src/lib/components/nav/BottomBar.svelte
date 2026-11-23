<script lang="ts">
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { entryActive, splitBottomBar, type NavEntry } from '$lib/nav';
  import Icon from '../Icon.svelte';
  import StatusDot from './StatusDot.svelte';

  /**
   * Phone navigation: four entries at the bottom, the rest under "Mehr" —
   * five slots leave each label room for two short lines instead of an
   * ellipsis.
   */
  let { entries, path }: { entries: NavEntry[]; path: string } = $props();

  const split = $derived(splitBottomBar(entries, entries.length === 5 ? 5 : 4));
  // Break opportunities after "/" and "-" ("Wartung/Health" wraps as two lines).
  const parts = (label: string) => label.split(/(?<=[/-])/);
  const moreActive = $derived(split.more.some((e) => entryActive(e, path)));
  // Updates behind "Mehr" are counted on its button.
  const moreUpdates = $derived(split.more.reduce((n, e) => n + (e.updates ?? 0), 0));
  const updateWords = (n: number) => (n === 1 ? t('market.update_one') : t('market.updates', { n }));
  let open = $state(false);
  let moreButton = $state<HTMLButtonElement>();
  let sheet = $state<HTMLDivElement>();

  // Navigating closes the sheet.
  $effect(() => {
    void path;
    open = false;
  });

  // Opening moves focus into the sheet.
  $effect(() => {
    if (open) sheet?.querySelector<HTMLElement>('a')?.focus();
  });

  function close() {
    open = false;
    moreButton?.focus();
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && open) {
      e.preventDefault();
      close();
    }
  }
</script>

<svelte:window {onkeydown} />

{#if open}
  <div class="sheet" id="nav-more" bind:this={sheet}>
    <ul>
      {#each split.more as e (e.href)}
        <li>
          <a href={e.href} aria-current={entryActive(e, path) ? 'page' : undefined}
            ><Icon path={e.icon} />{e.label}{#if e.status}<span class="status"><StatusDot status={e.status} /></span>{/if}{#if e.updates}<span
                class="count"
                role="img"
                aria-label={updateWords(e.updates)}
                title={updateWords(e.updates)}>{e.updates}</span
              >{/if}</a
          >
        </li>
      {/each}
    </ul>
  </div>
{/if}
<nav class="bar" aria-label={t('nav.label')}>
  {#each split.bar as e (e.href)}
    <a href={e.href} aria-current={entryActive(e, path) ? 'page' : undefined}>
      <span class="icon"
        ><Icon path={e.icon} />{#if e.updates}<span class="count" role="img" aria-label={updateWords(e.updates)} title={updateWords(e.updates)}>{e.updates}</span>{/if}</span
      >
      <span class="label">{#each parts(e.label) as part, i (i)}{#if i > 0}<wbr />{/if}{part}{/each}</span>
    </a>
  {/each}
  {#if split.more.length > 0}
    <button
      type="button"
      bind:this={moreButton}
      class:active={moreActive}
      aria-expanded={open}
      aria-controls="nav-more"
      onclick={() => (open = !open)}
    >
      <span class="icon"
        ><Icon path={appIcons.more} />{#if moreUpdates > 0}<span class="count" role="img" aria-label={updateWords(moreUpdates)} title={updateWords(moreUpdates)}
            >{moreUpdates}</span
          >{/if}</span
      >
      <span class="label">{t('nav.more')}</span>
    </button>
  {/if}
</nav>

<style>
  .bar {
    position: fixed;
    inset: auto 0 0 0;
    z-index: 20;
    box-sizing: content-box;
    height: var(--bottom-bar-height);
    display: flex;
    justify-content: space-around;
    background: color-mix(in srgb, var(--color-surface) 92%, transparent);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-top: 1px solid var(--color-border);
    padding: 0 var(--space-1) env(safe-area-inset-bottom);
  }
  .bar a,
  .bar button {
    flex: 1 1 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: flex-start;
    gap: 2px;
    padding: var(--space-2) 2px var(--space-1);
    font-size: 0.6875rem;
    font-weight: 500;
    line-height: 1.15;
    color: var(--color-text-muted);
    text-decoration: none;
    background: none;
    border-radius: var(--radius-m);
  }
  .bar button:hover {
    filter: none;
  }
  /* The icon sits in a pill that fills for the current page. */
  .bar :global(svg) {
    box-sizing: content-box;
    padding: 2px var(--space-3);
    border-radius: 999px;
  }
  .bar .icon {
    position: relative;
    display: flex;
  }
  /* At most two lines; only a single word wider than the slot is cut. */
  .bar .label {
    max-width: 100%;
    text-align: center;
    overflow: hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow-wrap: normal;
  }
  .bar [aria-current='page'],
  .bar .active {
    color: var(--color-text);
    font-weight: 700;
  }
  .bar [aria-current='page'] :global(svg),
  .bar .active :global(svg) {
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .sheet {
    position: fixed;
    inset: auto 0 calc(var(--bottom-bar-height) + 1px + env(safe-area-inset-bottom)) 0;
    z-index: 21;
    background: var(--color-surface-raised);
    border-top: 1px solid var(--color-border);
    border-radius: var(--radius-l) var(--radius-l) 0 0;
    box-shadow: var(--shadow-2);
    max-height: 60dvh;
    overflow: auto;
  }
  .sheet ul {
    list-style: none;
    margin: 0;
    padding: var(--space-2);
  }
  .sheet a {
    display: flex;
    gap: var(--space-3);
    align-items: center;
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    color: var(--color-text);
    text-decoration: none;
    border-radius: var(--radius-m);
  }
  .sheet .status {
    margin-left: auto;
    display: flex;
  }
  /* The number of available updates (as in the sidebar). */
  .count {
    min-width: 1.25rem;
    padding: 0 var(--space-1);
    box-sizing: border-box;
    border-radius: 999px;
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-size: var(--font-size-xs);
    font-weight: 700;
    line-height: 1.25rem;
    text-align: center;
  }
  .bar .count {
    position: absolute;
    top: -0.25rem;
    right: 0;
  }
  .sheet .count {
    margin-left: auto;
  }
  .sheet a[aria-current='page'] {
    background: var(--color-accent-soft);
    font-weight: 600;
  }
</style>
