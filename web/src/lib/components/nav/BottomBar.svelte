<script lang="ts">
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { isActive, splitBottomBar, type NavEntry } from '$lib/nav';
  import Icon from '../Icon.svelte';

  /** Phone navigation: up to five entries at the bottom, the rest under "Mehr". */
  let { entries, path }: { entries: NavEntry[]; path: string } = $props();

  const split = $derived(splitBottomBar(entries));
  const moreActive = $derived(split.more.some((e) => isActive(e.href, path)));
  let open = $state(false);

  // Navigating closes the sheet.
  $effect(() => {
    void path;
    open = false;
  });
</script>

{#if open}
  <div class="sheet" id="nav-more">
    <ul>
      {#each split.more as e (e.href)}
        <li>
          <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined}><Icon path={e.icon} />{e.label}</a>
        </li>
      {/each}
    </ul>
  </div>
{/if}
<nav class="bar" aria-label={t('nav.label')}>
  {#each split.bar as e (e.href)}
    <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined}>
      <Icon path={e.icon} />
      <span>{e.label}</span>
    </a>
  {/each}
  {#if split.more.length > 0}
    <button
      type="button"
      class:active={moreActive}
      aria-expanded={open}
      aria-controls="nav-more"
      onclick={() => (open = !open)}
    >
      <Icon path={appIcons.more} />
      <span>{t('nav.more')}</span>
    </button>
  {/if}
</nav>

<style>
  .bar {
    position: fixed;
    inset: auto 0 0 0;
    z-index: 20;
    display: flex;
    justify-content: space-around;
    background: var(--surface);
    border-top: 1px solid var(--border);
    padding-bottom: env(safe-area-inset-bottom);
  }
  .bar a,
  .bar button {
    flex: 1 1 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.1rem;
    padding: 0.45rem 0.15rem;
    font-size: 0.7rem;
    color: var(--muted);
    text-decoration: none;
    background: none;
    border-radius: 0;
  }
  .bar span {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .bar [aria-current='page'],
  .bar .active {
    color: var(--accent);
    font-weight: 700;
  }
  .sheet {
    position: fixed;
    inset: auto 0 calc(3.6rem + env(safe-area-inset-bottom)) 0;
    z-index: 21;
    background: var(--surface);
    border-top: 1px solid var(--border);
    box-shadow: 0 -4px 16px rgb(0 0 0 / 0.15);
    max-height: 60dvh;
    overflow: auto;
  }
  .sheet ul {
    list-style: none;
    margin: 0;
    padding: 0.5rem;
  }
  .sheet a {
    display: flex;
    gap: 0.6rem;
    align-items: center;
    padding: 0.7rem;
    color: var(--text);
    text-decoration: none;
    border-radius: 0.5rem;
  }
  .sheet a[aria-current='page'] {
    background: var(--accent);
    color: var(--accent-text);
  }
</style>
