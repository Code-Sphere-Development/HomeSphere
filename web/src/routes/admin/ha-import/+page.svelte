<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { Act } from '$lib/admin/act.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import HADashboards from '$lib/components/admin/HADashboards.svelte';
  import { canImport, gapText, haImportAvailable, importHAAutomation, listHAAutomations, sortItems, splitGaps, unavailableInfo, type HAItem, type HAList } from '$lib/haimport';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';

  const act = new Act();

  // The page has two parts: automations (default) and dashboards (?tab=dashboards).
  type Tab = 'automations' | 'dashboards';
  const startTab = (): Tab => (typeof location !== 'undefined' && new URLSearchParams(location.search).get('tab') === 'dashboards' ? 'dashboards' : 'automations');
  let tab = $state<Tab>(startTab());

  let data = $state<HAList | null>(null);
  let loadError = $state('');
  let doneName = $state('');
  let busyId = $state('');

  async function load() {
    try {
      data = await listHAAutomations();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  // Without the bridge plugin there is no assistant: the page only says so (and asks nothing of the core).
  const installed = $derived(haImportAvailable($app.plugins));
  const missing = unavailableInfo('no_plugin');
  onMount(() => {
    if (installed && tab === 'automations') void load();
  });
  // The automation list is loaded when its tab is shown for the first time.
  function show(next: Tab) {
    tab = next;
    if (next === 'automations' && data === null && !loadError) void load();
  }

  const items = $derived(sortItems(data?.automations ?? [], $locale));
  const statusText = (i: HAItem) => t(`haimport.status.${i.status}`);

  // $locale: the labels follow a change of the language.
  const columns = $derived.by(() => {
    void $locale;
    return [
      { key: 'alias', label: t('haimport.cols.alias'), sortable: true, value: (i: HAItem) => i.alias },
      { key: 'ha_state', label: t('haimport.cols.ha_state'), sortable: true, value: (i: HAItem) => (i.ha_enabled ? t('haimport.ha_active') : t('haimport.ha_inactive')), sortValue: (i: HAItem) => (i.ha_enabled ? 1 : 0) },
      { key: 'status', label: t('haimport.cols.status'), sortable: true, value: statusText },
      { key: 'gaps', label: t('haimport.cols.gaps'), sortable: false, value: (i: HAItem) => i.gaps.map(gapText).join(' ') }
    ];
  });

  async function doImport(i: HAItem) {
    busyId = i.id;
    doneName = '';
    const ok = await act.run(async () => {
      const r = await importHAAutomation(i.id);
      doneName = r.automation.name;
    });
    busyId = '';
    // A refused import (already imported, changed in HA) also changes what the list shows.
    await load();
    if (!ok) doneName = '';
  }
</script>

<svelte:head><title>{t('admin.haimport.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.haimport.title')}</h1>
{#if !installed}
  <section class="empty" aria-live="polite">
    <p>{missing.text}</p>
    <a class="btn secondary" href={missing.href}>{missing.link}</a>
  </section>
  <p><a href="/admin/automations">{t('haimport.back')}</a></p>
{:else}
<div class="tabs" role="tablist" aria-label={t('haimport.dash.tabs')}>
  <button type="button" role="tab" id="ha-tab-automations" aria-selected={tab === 'automations'} aria-controls="ha-panel" class:active={tab === 'automations'} onclick={() => show('automations')}>{t('haimport.dash.tab_automations')}</button>
  <button type="button" role="tab" id="ha-tab-dashboards" aria-selected={tab === 'dashboards'} aria-controls="ha-panel" class:active={tab === 'dashboards'} onclick={() => show('dashboards')}>{t('haimport.dash.tab')}</button>
</div>
<div id="ha-panel" role="tabpanel" aria-labelledby={`ha-tab-${tab}`}>
{#if tab === 'dashboards'}
  <HADashboards />
{:else}
<p class="meta">{t('haimport.intro')}</p>
<p><a href="/admin/automations">{t('haimport.back')}</a></p>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if doneName}<p class="meta" role="status">{t('haimport.done', { name: doneName })}</p>{/if}

{#if data === null}
  {#if !loadError}<p class="meta">{t('common.loading')}</p>{/if}
{:else if !data.available}
  {@const info = unavailableInfo(data.reason)}
  <section class="empty" aria-live="polite">
    <p>{info.text}</p>
    <a class="btn secondary" href={info.href}>{info.link}</a>
  </section>
{:else}
  <p class="meta">{t('haimport.legend')}</p>
  <DataTable {columns} rows={items} rowKey={(i) => i.id || i.entity_id} defaultSort={{ key: 'alias', dir: 'asc' }} caption={t('admin.haimport.title')} searchable searchPlaceholder={t('admin.search.automations')} empty={t('haimport.empty.none')}>
    {#snippet cell(i, col, text)}
      {#if col.key === 'alias'}
        <span class="name">{i.alias}</span>
        <div class="meta">{i.entity_id}</div>
        {#if i.suggestion === 'mode'}
          <div class="meta hint">{t('haimport.as_mode_hint')} <a href="/admin/helpers">{t('haimport.as_mode')}</a></div>
        {/if}
      {:else if col.key === 'ha_state'}
        {#if i.ha_enabled}
          <span class="ae-badge ae-warn" title={t('haimport.ha_hint')}>{t('haimport.ha_active')}</span>
        {:else}
          <span class="ae-badge">{t('haimport.ha_inactive')}</span>
        {/if}
      {:else if col.key === 'status'}
        <span class="ae-badge" class:ae-ok={i.status === 'translatable'} class:ae-warn={i.status === 'partial'} class:ae-problem={i.status === 'untranslatable'}>{text}</span>
      {:else if col.key === 'gaps'}
        {@const s = splitGaps(i.gaps)}
        {#if i.gaps.length === 0}
          <span class="meta">{t('haimport.gap_none')}</span>
        {:else}
          <!-- Reasons that block the import or lose something are open by default. -->
          <details open={i.status === 'untranslatable' || s.loosened.length > 0}>
            <summary>{t('haimport.gap_count', { n: s.omitted.length, l: s.loosened.length, m: s.notes.length })} – {t('haimport.show_gaps')}</summary>
            <ul class="gaps">
              {#each [...s.loosened, ...s.omitted, ...s.notes] as g, n (n)}
                <li class:note={g.severity === 'note'}>
                  <span class="ae-badge" class:ae-problem={g.severity === 'loosened'} class:ae-warn={g.severity === 'omit'}>{t(`haimport.severity.${g.severity}`)}</span>
                  {#if g.path}<code class="path" title={t('haimport.path', { path: g.path })}>{g.path}</code>{/if}
                  {gapText(g)}
                </li>
              {/each}
            </ul>
          </details>
        {/if}
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(i)}
      {#if i.imported_rule_id}
        <span class="ae-badge ae-ok">{t('haimport.imported')}</span>
        <a class="btn secondary" href="/admin/automations/{i.imported_rule_id}">{t('haimport.open_rule')}</a>
      {:else}
        <button type="button" disabled={act.busy || !canImport(i)} onclick={() => doImport(i)}>
          {busyId === i.id ? t('haimport.importing') : t('haimport.import')}
        </button>
      {/if}
    {/snippet}
  </DataTable>
{/if}
{/if}
</div>
{/if}

<style>
  .tabs {
    display: flex;
    gap: var(--space-2);
    margin: var(--space-3) 0 var(--space-4);
    border-bottom: 1px solid var(--color-border);
  }
  .tabs button {
    min-height: 40px;
    padding: var(--space-2) var(--space-4);
    border: 0;
    border-bottom: 2px solid transparent;
    background: none;
    color: var(--color-text-muted);
    font-weight: 600;
  }
  .tabs button.active {
    color: var(--color-text);
    border-bottom-color: var(--color-accent);
  }
  .empty {
    margin: var(--space-4) 0;
    padding: var(--space-4);
    border: 1px dashed var(--color-border);
    border-radius: var(--radius-m);
    max-width: 44rem;
  }
  .btn {
    display: inline-block;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 600;
    text-decoration: none;
  }
  .btn.secondary {
    background: var(--color-surface-raised);
    color: var(--color-text);
    border: 1px solid var(--color-border);
  }
  .name {
    font-weight: 600;
  }
  .hint {
    margin-top: var(--space-1);
    max-width: 36rem;
  }
  .gaps {
    margin: var(--space-2) 0 0;
    padding-left: 1.1rem;
    max-width: 44rem;
  }
  .gaps li.note {
    color: var(--color-text-muted);
  }
  .path {
    font-size: 0.8rem;
    margin-right: 0.35rem;
  }
</style>
