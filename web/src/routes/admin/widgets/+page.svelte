<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, request, requestForm } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatBytes, label } from '$lib/admin/format';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import { listSourcesOrNone, originLabel, type MarketSource } from '$lib/market';
  import { errorMessage } from '$lib/errors';
  import { formatDate, locale, t } from '$lib/i18n';
  import { localized, type LocalizedText } from '$lib/plugins';

  /**
   * Widget packages (Design §7): administrators upload a zip with
   * widget.yaml and ES modules; the core checks and installs it as widget
   * type x-<id>. Uploading a package with an installed ID updates it.
   */

  /** widgets.Package of internal/widgets. */
  interface WidgetPackage {
    id: string;
    type: string;
    version: string;
    title: LocalizedText;
    binding: string;
    bytes: number;
    installed_by: string;
    installed_at: string;
    /** "market" (installed from a source) or "upload". */
    origin: string;
    market_source: string;
  }

  const MAX_UPLOAD = 2 << 20;

  let packages = $state<WidgetPackage[]>([]);
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let file = $state<File | null>(null);
  let fileInput = $state<HTMLInputElement>();
  let uploadError = $state('');
  let notice = $state('');
  let changed = $state(false);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [list, srcs] = await Promise.all([
        request<{ widgets: WidgetPackage[] }>('GET', '/admin/widgets'),
        listSourcesOrNone().catch(() => [] as MarketSource[]) // only for the source names
      ]);
      packages = list.widgets;
      sources = srcs;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const pname = (p: WidgetPackage) => localized(p.title, $locale) || p.id;
  const columns = [
    { key: 'name', label: t('admin.widgets.name'), sortable: true, value: pname },
    { key: 'type', label: t('admin.widgets.type'), sortable: true, value: (p: WidgetPackage) => p.type },
    { key: 'version', label: t('admin.widgets.version'), value: (p: WidgetPackage) => p.version },
    { key: 'origin', label: t('market.origin.column'), sortable: true, value: (p: WidgetPackage) => originLabel(p.origin, p.market_source, sources) },
    { key: 'binding', label: t('admin.widgets.binding'), sortable: true, value: (p: WidgetPackage) => label('admin.widgets.bindings', p.binding) },
    { key: 'size', label: t('admin.widgets.size'), value: (p: WidgetPackage) => formatBytes(p.bytes) },
    { key: 'by', label: t('admin.widgets.installed_by'), sortable: true, value: (p: WidgetPackage) => p.installed_by },
    {
      key: 'at',
      label: t('admin.widgets.installed_at'),
      sortable: true,
      value: (p: WidgetPackage) => (p.installed_at ? formatDate(new Date(p.installed_at)) : ''),
      // By time, not by the formatted text ("10.1.2026" before "20.12.2025").
      sortValue: (p: WidgetPackage) => (p.installed_at ? Date.parse(p.installed_at) : null)
    }
  ];

  function pick(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const f = input.files?.[0] ?? null;
    uploadError = '';
    notice = '';
    file = null;
    if (!f) return;
    if (f.size > MAX_UPLOAD) {
      uploadError = t('admin.widgets.too_large');
      input.value = '';
      return;
    }
    file = f;
  }

  async function upload() {
    const f = file;
    if (!f || act.busy) return;
    uploadError = '';
    notice = '';
    act.busy = true;
    try {
      const form = new FormData();
      form.append('package', f, f.name);
      const p = await requestForm<WidgetPackage>('POST', '/admin/widgets', form);
      const before = packages.find((x) => x.id === p.id);
      notice = before
        ? t('admin.widgets.updated', { name: pname(p), previous: before.version, version: p.version })
        : t('admin.widgets.installed', { name: pname(p), version: p.version });
      changed = true;
      file = null;
      if (fileInput) fileInput.value = '';
      await load();
    } catch (e) {
      uploadError =
        e instanceof ApiError && e.code === 'invalid_input' && e.message !== e.code
          ? t('admin.widgets.rejected', { reason: e.message })
          : e instanceof ApiError && e.code === 'too_large'
            ? t('admin.widgets.too_large')
            : errorMessage(e);
    } finally {
      act.busy = false;
    }
  }

  async function remove(p: WidgetPackage) {
    notice = '';
    if (await act.run(() => request('DELETE', `/admin/widgets/${encodeURIComponent(p.id)}`))) {
      notice = t('admin.widgets.removed', { name: pname(p) });
      changed = true;
      await load();
    }
  }
</script>

<svelte:head><title>{t('admin.widgets.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.widgets.title')}</h1>

<div class="warnbox" role="note">
  <strong>{t('admin.widgets.warning_title')}:</strong>
  {t('admin.widgets.warning')}
</div>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if notice}
  <p role="status">{notice}{#if changed}{' '}{t('admin.widgets.reload_hint')}{/if}</p>
{/if}

<section aria-labelledby="w-list">
  <h2 id="w-list">{t('admin.widgets.list')}</h2>
  {#if loaded}
    <DataTable
      {columns}
      rows={packages}
      rowKey={(p) => p.id}
      defaultSort={{ key: 'name', dir: 'asc' }}
      caption={t('admin.widgets.list')}
      empty={t('admin.widgets.empty')}
    >
      {#snippet actions(p)}
        {#if p.origin === 'market'}
          <a href="/admin/market/installed">{t('market.origin.manage')}</a>
        {:else}
          <button
            type="button"
            class="danger"
            disabled={act.busy}
            onclick={() => confirm.ask(t('admin.widgets.confirm_remove', { name: pname(p) }), () => remove(p), t('admin.widgets.remove'))}
            >{t('admin.widgets.remove')}</button
          >
        {/if}
      {/snippet}
    </DataTable>
  {:else}
    <p class="meta">{t('common.loading')}</p>
  {/if}
</section>

<section class="card block" aria-labelledby="w-upload">
  <h2 id="w-upload">{t('admin.widgets.upload')}</h2>
  <p class="meta">{t('admin.widgets.upload_hint')}</p>
  <label class="field">
    <span>{t('admin.widgets.file')}</span>
    <input bind:this={fileInput} type="file" accept=".zip,application/zip" onchange={pick} />
  </label>
  {#if uploadError}<p class="error" role="alert">{uploadError}</p>{/if}
  <div class="actions">
    <button type="button" disabled={!file || act.busy} onclick={upload}>{t('admin.widgets.install')}</button>
  </div>
</section>

<ConfirmHost c={confirm} />

<style>
  h2 {
    font-size: 1.15rem;
    margin: 1.2rem 0 0.5rem;
  }
  .block {
    margin: 1.2rem 0;
    max-width: 40rem;
  }
  .block h2 {
    margin-top: 0;
  }
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
    max-width: 48rem;
  }
</style>
