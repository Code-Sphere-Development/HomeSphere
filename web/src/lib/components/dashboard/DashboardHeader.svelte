<script lang="ts">
  import { mdiPencil } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import type { Tab } from '$lib/dashboards';
  import { t } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import Icon from '../Icon.svelte';

  /**
   * The header of a dashboard page: its title (null: none, e.g. in kiosk
   * mode), the actions on the right (today "Bearbeiten") and, with more
   * than one tab, the tab bar. Each tab is a link to /d/<slug>/<tab-id>; the
   * current one is marked with aria-current. On a phone the bar scrolls
   * sideways. onsettings: a pencil next to the title opens the dashboard
   * settings (the editor passes it for own dashboards only).
   */
  let {
    title,
    slug,
    tabs,
    current,
    actions,
    onsettings
  }: {
    title: string | null;
    slug: string;
    tabs: Tab[];
    /** The id of the tab shown. */
    current: string;
    actions?: Snippet;
    onsettings?: () => void;
  } = $props();

  const href = (id: string) => `/d/${encodeURIComponent(slug)}/${encodeURIComponent(id)}`;
</script>

{#if title !== null || actions}
  <div class="page-head">
    {#if title !== null && onsettings}
      <div class="title">
        <h1 class="page-title">{title}</h1>
        <button type="button" class="secondary settings" aria-label={t('editor.settings.title')} title={t('editor.settings.title')} onclick={onsettings}>
          <Icon path={mdiPencil} size="1.1em" />
        </button>
      </div>
    {:else if title !== null}<h1 class="page-title">{title}</h1>{/if}
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </div>
{/if}
{#if tabs.length > 1}
  <nav class="tabs" aria-label={t('dashboard.tabs')}>
    {#each tabs as tab (tab.id)}
      <a href={href(tab.id)} aria-current={tab.id === current ? 'page' : undefined}>
        {#if tab.icon}<Icon path={iconPath(tab.icon)} size="1.1em" />{/if}
        <span>{tab.title || tab.id}</span>
      </a>
    {/each}
  </nav>
{/if}

<style>
  .title {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
  }
  .settings {
    flex: none;
    display: inline-flex;
    align-items: center;
    padding: var(--space-2);
  }
  .tabs {
    display: flex;
    gap: var(--space-1);
    margin: 0 var(--shell-actions, 0) var(--space-4) 0;
    border-bottom: 1px solid var(--color-border);
    overflow-x: auto;
    scrollbar-width: none;
    -webkit-overflow-scrolling: touch;
  }
  .tabs::-webkit-scrollbar {
    display: none;
  }
  a {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.75rem;
    padding: 0 var(--space-4);
    margin-bottom: -1px;
    border-bottom: 3px solid transparent;
    color: var(--color-text-muted);
    font-weight: 600;
    text-decoration: none;
    white-space: nowrap;
  }
  a:hover {
    color: var(--color-text);
  }
  /* The current tab: accent underline and full-strength text (not colour alone). */
  a[aria-current='page'] {
    color: var(--color-text);
    border-bottom-color: var(--color-accent);
  }
</style>
