<script lang="ts">
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { isActive, type NavEntry, type NavModel } from '$lib/nav';
  import Icon from '../Icon.svelte';
  import StatusDot from './StatusDot.svelte';

  /**
   * Tablet/desktop navigation: dashboards, device list, plugin pages,
   * settings. compact (tablet): only icons, a toggle unfolds the full list
   * over the content; navigating, Escape or a click outside folds it again.
   */
  let { model, path, compact = false }: { model: NavModel; path: string; compact?: boolean } = $props();

  let expanded = $state(false);
  let nav = $state<HTMLElement>();
  const iconOnly = $derived(compact && !expanded);

  // Navigating (or leaving the tablet layout) folds the list.
  $effect(() => {
    void path;
    void compact;
    expanded = false;
  });

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && expanded) {
      e.preventDefault();
      expanded = false;
      nav?.querySelector<HTMLElement>('.toggle')?.focus();
    }
  }

  function onpointerdown(e: PointerEvent) {
    if (expanded && nav && !nav.contains(e.target as Node)) expanded = false;
  }
</script>

<svelte:window {onkeydown} {onpointerdown} />

{#snippet entry(e: NavEntry)}
  <li>
    <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined} title={iconOnly ? e.label : undefined}>
      <Icon path={e.icon} size="1.25rem" />
      <span class="label">{e.label}</span>
      {#if e.status}<span class="status"><StatusDot status={e.status} /></span>{/if}
    </a>
  </li>
{/snippet}

<nav
  class="sidebar"
  class:icon-only={iconOnly}
  class:overlay={compact && expanded}
  aria-label={t('nav.label')}
  bind:this={nav}
>
  <div class="head">
    {#if compact}
      <button
        type="button"
        class="toggle"
        aria-expanded={expanded}
        aria-label={expanded ? t('nav.collapse') : t('nav.expand')}
        onclick={() => (expanded = !expanded)}
      >
        <Icon path={expanded ? appIcons.collapseNav : appIcons.expandNav} size="1.25rem" />
      </button>
    {:else}
      <span class="mark" aria-hidden="true"></span>
    {/if}
    <p class="brand label">{t('common.app_name')}</p>
  </div>
  <ul>
    {#each model.main as e (e.href)}{@render entry(e)}{/each}
  </ul>
  {#if model.apps.length > 0}
    <p class="group"><span class="label">{t('nav.apps')}</span></p>
    <ul>
      {#each model.apps as e (e.href)}{@render entry(e)}{/each}
    </ul>
  {/if}
  {#each model.plugins as p (p.id)}
    <p class="group"><span class="label">{p.name}</span></p>
    <ul>
      {#each p.entries as e (e.href)}{@render entry(e)}{/each}
    </ul>
  {/each}
  <ul class="tail">
    {#each model.tail as e (e.href)}{@render entry(e)}{/each}
  </ul>
</nav>

<style>
  .sidebar {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    width: var(--sidebar-width);
    height: 100%;
    overflow-y: auto;
    padding: max(var(--space-3), env(safe-area-inset-top)) var(--space-2) var(--space-3);
    background: var(--color-surface);
    border-right: 1px solid var(--color-border);
    box-sizing: border-box;
  }
  .sidebar.icon-only {
    width: var(--sidebar-compact-width);
  }
  .sidebar.overlay {
    position: relative;
    z-index: 30;
    box-shadow: var(--shadow-2);
  }
  @media (prefers-reduced-motion: no-preference) {
    .sidebar {
      transition: width 140ms ease-out;
    }
  }
  .head {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.5rem;
    padding: 0 var(--space-1) var(--space-2);
  }
  .mark {
    flex: none;
    width: 1.25rem;
    height: 1.25rem;
    margin-left: var(--space-1);
    border-radius: var(--radius-s);
    /* the accent square with a lit ("on") corner */
    background: linear-gradient(135deg, var(--color-accent) 0 62%, var(--color-on) 62% 100%);
  }
  .brand {
    margin: 0;
    font-weight: 700;
    font-size: var(--font-size-m);
    letter-spacing: 0.01em;
    white-space: nowrap;
  }
  .toggle {
    flex: none;
    display: grid;
    place-items: center;
    width: 2.5rem;
    height: 2.5rem;
    padding: 0;
    border-radius: var(--radius-m);
    background: none;
    color: var(--color-text);
  }
  .toggle:hover {
    background: var(--color-bg);
  }
  .group {
    margin: var(--space-3) var(--space-3) var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .icon-only .group {
    height: 1px;
    margin: var(--space-2) var(--space-2);
    background: var(--color-border);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .tail {
    margin-top: auto;
    padding-top: var(--space-4);
  }
  a {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.5rem;
    padding: 0 var(--space-3);
    border-radius: var(--radius-m);
    color: var(--color-text);
    text-decoration: none;
    font-size: var(--font-size-m);
    white-space: nowrap;
  }
  .icon-only a {
    justify-content: center;
    padding: 0;
  }
  a:hover {
    background: var(--color-bg);
  }
  /* The current page: tint, a bar on the leading edge and bold text. */
  a[aria-current='page'] {
    background: color-mix(in srgb, var(--color-accent) 13%, var(--color-surface));
    font-weight: 600;
  }
  a[aria-current='page']::before {
    content: '';
    position: absolute;
    left: 0;
    top: 0.5rem;
    bottom: 0.5rem;
    width: 3px;
    border-radius: 0 3px 3px 0;
    background: var(--color-accent);
  }
  a[aria-current='page'] :global(svg) {
    color: var(--color-accent);
  }
  .status {
    margin-left: auto;
    display: flex;
  }
  /* Icon only: the dot sits on the icon's corner. */
  .icon-only .status {
    position: absolute;
    top: 0.5rem;
    right: 0.5rem;
    margin: 0;
  }
  .label {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  /* Icon only: the names stay for screen readers (and the e2e tests). */
  .icon-only .label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
