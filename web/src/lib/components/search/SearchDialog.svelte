<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { mdiCogOutline, mdiDevices, mdiFloorPlan, mdiMagnify, mdiRobot, mdiViewDashboardOutline } from '@mdi/js';
  import { goto } from '$app/navigation';
  import { locale, t } from '$lib/i18n';
  import { flatHits, moveActive, search, type SearchGroupId, type SearchItem } from '$lib/search';
  import { cachedSources, refreshSources, type Sources } from '$lib/searchSources';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';

  /**
   * The global search as a dialog: a combobox with a grouped list. Dashboards
   * and pages are there at once; devices, rooms and automations (admins) come
   * from the lists the Verwaltung uses: the first opening loads them, later
   * ones show the cache and refresh in the background. Arrow keys walk over
   * the groups, Enter opens, Escape closes (the dialog).
   */
  let { fixed, user, isAdmin, onclose }: { fixed: SearchItem[]; user: string; isAdmin: boolean; onclose: () => void } = $props();

  const GROUP_ICON: Record<SearchGroupId, string> = {
    dashboards: mdiViewDashboardOutline,
    devices: mdiDevices,
    rooms: mdiFloorPlan,
    automations: mdiRobot,
    pages: mdiCogOutline
  };

  const uid = Math.random().toString(36).slice(2);
  const listId = `search-list-${uid}`;
  const optionId = (i: number) => `search-opt-${uid}-${i}`;

  let query = $state('');
  let active = $state(0);
  // svelte-ignore state_referenced_locally (the user is fixed while the dialog is open)
  let loaded = $state<Sources>(cachedSources(user, isAdmin));
  let input = $state<HTMLInputElement>();
  let list = $state<HTMLElement>();

  onMount(() => {
    // The dialog focuses its first control (the close button) after this; the field is the one to type in.
    void tick().then(() => input?.focus());
    void refreshSources(user, isAdmin, (p) => (loaded = { ...loaded, ...p }));
  });

  const items = $derived([...fixed, ...(loaded.devices ?? []), ...(loaded.rooms ?? []), ...(loaded.automations ?? [])]);
  const groups = $derived(search(items, query, $locale));
  const hits = $derived(flatHits(groups));
  // The first hit is selected again whenever the query (or the data) changes.
  $effect(() => {
    void query;
    void hits.length;
    active = hits.length > 0 ? 0 : -1;
  });

  async function scrollToActive() {
    await tick();
    document.getElementById(optionId(active))?.scrollIntoView?.({ block: 'nearest' });
  }

  function open(item: SearchItem | undefined) {
    if (!item) return;
    onclose();
    void goto(item.href);
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      active = moveActive(active, e.key === 'ArrowDown' ? 1 : -1, hits.length);
      void scrollToActive();
    } else if (e.key === 'Enter' && !e.isComposing) {
      e.preventDefault();
      open(hits[active]);
    }
  }

  // The running index of an item over all groups (the option ids and the selection).
  const indexOf = (item: SearchItem) => hits.indexOf(item);
</script>

<Dialog title={t('search.title')} oncancel={onclose} closable backdropCancel>
  <div class="search">
    <div class="field-row">
      <Icon path={mdiMagnify} size="1.25rem" />
      <input
        bind:this={input}
        bind:value={query}
        type="search"
        role="combobox"
        aria-expanded="true"
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={active >= 0 ? optionId(active) : undefined}
        aria-label={t('search.title')}
        placeholder={t('search.placeholder')}
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        enterkeyhint="go"
        {onkeydown}
      />
    </div>
    <div class="list" id={listId} role="listbox" aria-label={t('search.results')} bind:this={list}>
      {#each groups as g (g.id)}
        <div role="group" aria-labelledby="{listId}-{g.id}">
          <div class="grp" id="{listId}-{g.id}">{t(`search.group.${g.id}`)}</div>
          {#each g.items as item (item.id)}
            {@const i = indexOf(item)}
            <!-- svelte-ignore a11y_click_events_have_key_events (the combobox input handles the keys) -->
            <div id={optionId(i)} class="row" class:sel={i === active} role="option" aria-selected={i === active} tabindex="-1" onclick={() => open(item)}>
              <span class="ic"><Icon path={item.icon ?? GROUP_ICON[item.group]} size="1.25rem" /></span>
              <span class="g">
                <span class="n">{item.label}</span>
                {#if item.sub}<span class="sub">{item.sub}</span>{/if}
              </span>
              {#if i === active}<span class="hint" aria-hidden="true">↵</span>{/if}
            </div>
          {/each}
        </div>
      {/each}
      {#if hits.length === 0}
        <p class="none" role="presentation">{query.trim() ? t('search.none', { q: query.trim() }) : t('search.empty')}</p>
      {/if}
    </div>
  </div>
</Dialog>

<style>
  .search {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
  }
  .field-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    color: var(--color-text-muted);
  }
  .field-row input {
    flex: 1;
    min-width: 0;
    width: 100%;
  }
  .list {
    max-height: min(60dvh, 28rem);
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  @media (max-width: 600px) {
    .list {
      max-height: calc(100dvh - 11rem);
    }
  }
  .grp {
    margin: var(--space-3) var(--space-2) var(--space-1);
    font-size: var(--font-size-xs);
    font-weight: 650;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.75rem;
    padding: var(--space-1) var(--space-2);
    border-radius: var(--radius-m);
    cursor: pointer;
    min-width: 0;
  }
  .row:hover {
    background: var(--color-bg);
  }
  .row.sel {
    background: var(--color-accent-soft);
  }
  .ic {
    flex: none;
    display: grid;
    color: var(--color-accent);
  }
  .g {
    display: grid;
    min-width: 0;
    flex: 1;
  }
  .n {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hint {
    flex: none;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .none {
    margin: var(--space-4) var(--space-2);
    color: var(--color-text-muted);
  }
</style>
