<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { Act } from '$lib/admin/act.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { canImportDashboard, importHADashboard, listHADashboards, previewHADashboard, reportText, sortDashboards, sortReport, STATUS_RANK, type DashboardImportResult, type DashboardPreview, type HADashboard, type HADashboardList, type ReportItem } from '$lib/hadashboards';
  import { unavailableInfo } from '$lib/haimport';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';

  const act = new Act();

  let data = $state<HADashboardList | null>(null);
  let loadError = $state('');
  let preview = $state<{ source: HADashboard; result: DashboardPreview } | null>(null);
  let confirming = $state(false);
  let created = $state<DashboardImportResult | null>(null);
  let busyPath = $state<string | null>(null);

  async function load() {
    try {
      data = await listHADashboards();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(() => void load());

  const dashboards = $derived(sortDashboards(data?.dashboards ?? [], $locale));
  const report = $derived(sortReport(preview?.result.items ?? [], $locale));
  const label = (d: HADashboard) => d.title + (d.default ? ` (${t('haimport.dash.default')})` : '');

  const dashColumns = $derived.by(() => {
    void $locale;
    return [
      { key: 'title', label: t('haimport.dash.cols.title'), sortable: true, value: (d: HADashboard) => label(d), sortValue: (d: HADashboard) => (d.default ? '0' : '1' + d.title.toLowerCase()) },
      { key: 'url_path', label: t('haimport.dash.cols.path'), sortable: true, value: (d: HADashboard) => d.url_path || '–' },
      { key: 'mode', label: t('haimport.dash.cols.mode'), sortable: true, value: (d: HADashboard) => d.mode },
      { key: 'views', label: t('haimport.dash.cols.views'), sortable: true, value: (d: HADashboard) => (d.error ? '' : d.views) }
    ];
  });
  const reportColumns = $derived.by(() => {
    void $locale;
    return [
      { key: 'status', label: t('haimport.dash.cols.status'), sortable: true, value: (i: ReportItem) => t(`haimport.dash.status.${i.status}`), sortValue: (i: ReportItem) => [STATUS_RANK[i.status], i.view, i.card, i.path] },
      { key: 'view', label: t('haimport.dash.cols.view'), sortable: true, value: (i: ReportItem) => i.view },
      { key: 'card', label: t('haimport.dash.cols.card'), sortable: true, value: (i: ReportItem) => i.card },
      { key: 'result', label: t('haimport.dash.cols.result'), sortable: true, value: (i: ReportItem) => reportText(i) }
    ];
  });

  async function showPreview(d: HADashboard) {
    busyPath = d.url_path;
    created = null;
    await act.run(async () => {
      preview = { source: d, result: await previewHADashboard(d.url_path) };
    });
    busyPath = null;
  }

  async function create() {
    if (!preview) return;
    const source = preview.source;
    confirming = false;
    created = null;
    await act.run(async () => {
      created = await importHADashboard(source.url_path);
    });
  }
</script>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if created}
  <p class="meta" role="status">
    {t('haimport.dash.done', { name: created.dashboard.title })}
    <a href="/d/{created.dashboard.slug}">{t('haimport.dash.open')}</a>
  </p>
{/if}

<p class="meta">{t('haimport.dash.intro')}</p>

{#if data === null}
  {#if !loadError}<p class="meta">{t('common.loading')}</p>{/if}
{:else if !data.available}
  {@const info = unavailableInfo(data.reason)}
  <section class="empty" aria-live="polite">
    <p>{info.text}</p>
    <a class="btn secondary" href={info.href}>{info.link}</a>
  </section>
{:else}
  <DataTable columns={dashColumns} rows={dashboards} rowKey={(d) => d.url_path || '(default)'} defaultSort={{ key: 'title', dir: 'asc' }} caption={t('haimport.dash.list')} searchable searchPlaceholder={t('admin.search.dashboards')} empty={t('haimport.dash.empty')}>
    {#snippet cell(d, col, text)}
      {#if col.key === 'title'}
        <span class="name">{label(d)}</span>
        {#if d.error}<div class="meta">{t(`haimport.dash.error.${d.error}`)}</div>{/if}
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(d)}
      <button type="button" disabled={act.busy || !canImportDashboard(d)} onclick={() => showPreview(d)}>
        {busyPath === d.url_path ? t('haimport.dash.loading') : t('haimport.dash.preview')}
      </button>
    {/snippet}
  </DataTable>
{/if}

{#if preview}
  <section class="preview" aria-labelledby="ha-dash-preview">
    <h2 id="ha-dash-preview">{t('haimport.dash.preview_title', { name: preview.result.title })}</h2>
    <p class="meta">
      {t('haimport.dash.counts', { a: preview.result.counts.adopted, r: preview.result.counts.replaced, i: preview.result.counts.impossible, w: preview.result.widgets })}
    </p>
    <p class="meta">{t('haimport.dash.legend')}</p>
    <DataTable columns={reportColumns} rows={report} rowKey={(i) => i.path + '|' + (i.code ?? '') + '|' + (i.detail ?? '')} defaultSort={{ key: 'status', dir: 'asc' }} caption={t('haimport.dash.report')} empty={t('haimport.dash.report_empty')}>
      {#snippet cell(i, col, text)}
        {#if col.key === 'status'}
          <span class="ae-badge" class:ae-ok={i.status === 'adopted'} class:ae-warn={i.status === 'replaced'} class:ae-problem={i.status === 'impossible'}>{text}</span>
        {:else if col.key === 'card'}
          <code>{i.card}</code>
          {#if i.widget}<div class="meta">→ {i.widget}</div>{/if}
        {:else}{text}{/if}
      {/snippet}
    </DataTable>
    <p>
      <button type="button" disabled={act.busy || preview.result.widgets === 0} onclick={() => (confirming = true)}>{t('haimport.dash.create')}</button>
    </p>
  </section>
{/if}

{#if confirming && preview}
  <Dialog title={t('haimport.dash.confirm_title')} oncancel={() => (confirming = false)}>
    <p>{t('haimport.dash.confirm', { name: preview.result.title })}</p>
    <p class="meta">{t('haimport.dash.confirm_hint')}</p>
    {#snippet footer()}
      <button type="button" class="secondary" onclick={() => (confirming = false)}>{t('common.cancel')}</button>
      <button type="button" disabled={act.busy} onclick={create}>{t('haimport.dash.create')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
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
  .preview {
    margin-top: var(--space-5);
  }
</style>
