<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, request, requestForm } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatBytes, label } from '$lib/admin/format';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import FileUpload from '$lib/components/FileUpload.svelte';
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
    /** "market" (installed from a source), "github" (from releases) or "upload". */
    origin: string;
    market_source: string;
    github?: GitHubRecord;
  }

  /** widgetgh.Record with update_available. */
  interface GitHubRecord {
    repo: string;
    tag: string;
    latest_tag: string;
    latest_version: string;
    checked_at: string | null;
    last_error: string;
    update_available: boolean;
  }

  const MAX_UPLOAD = 2 << 20;

  let packages = $state<WidgetPackage[]>([]);
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let file = $state<File | null>(null);
  let uploadError = $state('');
  let notice = $state('');
  let repo = $state('');
  let repoError = $state('');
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
    {
      key: 'version',
      label: t('admin.widgets.version'),
      value: (p: WidgetPackage) => (p.github?.update_available ? `${p.version} → ${p.github.latest_version || p.github.latest_tag}` : p.version)
    },
    {
      key: 'origin',
      label: t('market.origin.column'),
      sortable: true,
      value: (p: WidgetPackage) => (p.github ? `GitHub · ${p.github.repo}` : originLabel(p.origin, p.market_source, sources))
    },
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

  const githubError = (e: unknown) =>
    e instanceof ApiError && e.code === 'invalid_input' && e.message !== e.code
      ? t('admin.widgets.github.rejected', { reason: e.message })
      : e instanceof ApiError && e.code === 'source_unreachable'
        ? t('admin.widgets.github.unreachable', { reason: e.message })
        : errorMessage(e);

  async function installFromGitHub(e: Event | null, replace = false) {
    e?.preventDefault();
    if (!repo.trim() || act.busy) return;
    repoError = '';
    notice = '';
    act.busy = true;
    try {
      const p = await request<WidgetPackage>('POST', '/admin/widgets/github', { repo: repo.trim(), replace });
      const before = packages.find((x) => x.id === p.id);
      notice = before
        ? t('admin.widgets.updated', { name: pname(p), previous: before.version, version: p.version })
        : t('admin.widgets.installed', { name: pname(p), version: p.version });
      changed = true;
      repo = '';
      await load();
    } catch (err) {
      if (err instanceof ApiError && err.code === 'id_taken') {
        // The release's package is installed from elsewhere: replace only on request.
        act.busy = false;
        confirm.ask(t('admin.widgets.github.confirm_replace'), () => installFromGitHub(null, true), t('admin.widgets.github.replace'));
        return;
      }
      repoError = githubError(err);
    } finally {
      act.busy = false;
    }
  }

  async function checkUpdate(p: WidgetPackage) {
    notice = '';
    let rec: GitHubRecord | undefined;
    if (await act.run(async () => (rec = await request<GitHubRecord>('POST', `/admin/widgets/${encodeURIComponent(p.id)}/github/check`)))) {
      notice = rec!.last_error
        ? t('admin.widgets.github.check_failed', { name: pname(p), reason: rec!.last_error })
        : rec!.update_available
          ? t('admin.widgets.github.update_found', { name: pname(p), version: rec!.latest_version || rec!.latest_tag })
          : t('admin.widgets.github.up_to_date', { name: pname(p) });
      await load();
    }
  }

  async function update(p: WidgetPackage) {
    notice = '';
    let next: WidgetPackage | undefined;
    act.error = '';
    act.busy = true;
    try {
      next = await request<WidgetPackage>('POST', `/admin/widgets/${encodeURIComponent(p.id)}/github/update`);
      notice = t('admin.widgets.updated', { name: pname(p), previous: p.version, version: next.version });
      changed = true;
      await load();
    } catch (err) {
      act.error = err instanceof ApiError && err.code === 'up_to_date' ? t('admin.widgets.github.up_to_date', { name: pname(p) }) : githubError(err);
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
          {#if p.github}
            <a class="btn secondary" href={`https://github.com/${p.github.repo}`} target="_blank" rel="noopener noreferrer">{t('admin.widgets.github.open')}</a>
            {#if p.github.update_available}
              <button type="button" disabled={act.busy} onclick={() => update(p)}>{t('admin.widgets.github.update', { version: p.github.latest_version || p.github.latest_tag })}</button>
            {:else}
              <button type="button" class="secondary" disabled={act.busy} onclick={() => checkUpdate(p)}>{t('admin.widgets.github.check')}</button>
            {/if}
          {/if}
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

<section class="card block" aria-labelledby="w-github">
  <h2 id="w-github">{t('admin.widgets.github.title')}</h2>
  <p class="meta">{t('admin.widgets.github.hint')}</p>
  <form class="github" onsubmit={installFromGitHub}>
    <label class="field">
      <span>{t('admin.widgets.github.repo')}</span>
      <input bind:value={repo} placeholder="https://github.com/owner/repo" autocomplete="off" spellcheck="false" oninput={() => (repoError = '')} />
    </label>
    <div class="actions"><button type="submit" disabled={!repo.trim() || act.busy}>{t('admin.widgets.github.install')}</button></div>
  </form>
  {#if repoError}<p class="error" role="alert">{repoError}</p>{/if}
</section>

<section class="card block" aria-labelledby="w-upload">
  <h2 id="w-upload">{t('admin.widgets.upload')}</h2>
  <p class="meta">{t('admin.widgets.upload_hint')}</p>
  <FileUpload
    label={t('admin.widgets.file')}
    accept=".zip,application/zip"
    maxBytes={MAX_UPLOAD}
    tooLarge={t('admin.widgets.too_large')}
    bind:file
    onchange={() => ((uploadError = ''), (notice = ''))}
  />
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
