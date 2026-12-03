<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { label } from '$lib/admin/format';
  import { formatDate, locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { reloadPlugins } from '$lib/stores/app';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { mdiCog, mdiDelete, mdiDownload, mdiOpenInNew, mdiPower, mdiPowerOff, mdiRefresh } from '@mdi/js';
  import { listInstalledPackages, listSourcesOrNone, originLabel, type MarketSource } from '$lib/market';
  import { reloadUpdates } from '$lib/updates';

  /** plugingh.Record with update_available (a plugin installed from GitHub). */
  interface GitHubRecord {
    plugin_id: string;
    repo: string;
    tag: string;
    version: string;
    latest_tag: string;
    latest_version: string;
    checked_at: string | null;
    last_error: string;
    update_available: boolean;
  }

  interface AdminPlugin {
    id: string;
    name: LocalizedText;
    version: string;
    builtin: boolean;
    origin: string;
    market_source: string;
    enabled: boolean;
    status: string;
    last_error: string;
    restarts_24h: number;
    updated_at: string | null;
    has_config: boolean;
    /** Set for origin "github"; status "missing": the files are gone. */
    github?: GitHubRecord;
  }

  let plugins = $state<AdminPlugin[]>([]);
  let sources = $state<MarketSource[]>([]);
  // Market plugins with a newer version (ID -> version): updated on the marketplace's installed page.
  let marketNewer = $state<Record<string, string>>({});
  // The "check now" run: busy, its summary line and its failed checks.
  let checking = $state(false);
  let checkSummary = $state('');
  let checkErrors = $state<string[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let notice = $state('');
  // The "install from GitHub" dialog: null when closed.
  let gh = $state<null | { repo: string; trust: boolean; error: string }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [list, srcs] = await Promise.all([
        request<{ plugins: AdminPlugin[] }>('GET', '/admin/plugins'),
        listSourcesOrNone().catch(() => [] as MarketSource[]) // only for the source names
      ]);
      marketNewer = await listInstalledPackages()
        .then((l) => Object.fromEntries(l.filter((p) => p.type === 'plugin' && p.update_available).map((p) => [p.id, p.update_version])))
        .catch(() => ({}));
      plugins = list.plugins;
      sources = srcs;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const pname = (p: AdminPlugin) => localized(p.name, $locale) || p.id;
  // Only origins outside the supported channels are worth a word: bundled
  // plugins and those from an official source stay blank. The status column
  // already says "deaktiviert", so there is no separate enabled column.
  const unofficialOrigin = (p: AdminPlugin) => {
    if (p.github) return `GitHub · ${p.github.repo}`;
    if (p.origin === 'bundled') return '';
    if (p.origin === 'market' && sources.find((x) => x.id === p.market_source)?.official) return '';
    return originLabel(p.origin, p.market_source, sources);
  };

  const columns = [
    { key: 'name', label: t('admin.plugins.name'), sortable: true, value: pname },
    {
      key: 'version',
      label: t('admin.plugins.version'),
      sortable: true,
      value: (p: AdminPlugin) =>
        p.github?.update_available ? `${p.version} → ${p.github.latest_version || p.github.latest_tag}` : marketNewer[p.id] ? `${p.version} → ${marketNewer[p.id]}` : p.version
    },
    { key: 'origin', label: t('market.origin.column'), sortable: true, value: unofficialOrigin },
    { key: 'status', label: t('admin.plugins.status'), sortable: true, value: (p: AdminPlugin) => label('admin.plugins.statuses', p.status) },
    { key: 'restarts', label: t('admin.plugins.restarts'), sortable: true, value: (p: AdminPlugin) => p.restarts_24h },
    { key: 'error', label: t('admin.plugins.last_error'), value: (p: AdminPlugin) => p.last_error },
    { key: 'updated', label: t('admin.plugins.updated'), value: (p: AdminPlugin) => (p.updated_at ? formatDate(new Date(p.updated_at)) : '') }
  ];

  async function toggle(p: AdminPlugin) {
    const ok = await act.run(() => request('POST', `/admin/plugins/${encodeURIComponent(p.id)}/${p.enabled ? 'disable' : 'enable'}`));
    if (ok) {
      await load();
      void reloadPlugins();
    }
  }

  /** Looks for updates of everything now (POST /admin/plugins/check-updates), then refreshes list, counter and banner. */
  async function checkAll() {
    checking = true;
    checkSummary = '';
    checkErrors = [];
    act.error = '';
    try {
      const r = await request<{ checked: number; updates: unknown[]; errors: { id: string; error: string }[] }>('POST', '/admin/plugins/check-updates');
      const n = r.updates.length;
      checkSummary = t(n === 0 ? 'admin.plugins.check.summary_none' : n === 1 ? 'admin.plugins.check.summary_one' : 'admin.plugins.check.summary_many', { checked: r.checked, updates: n });
      checkErrors = r.errors.map((e) => `${e.id}: ${e.error}`);
      await load();
      await reloadUpdates($locale);
    } catch (e) {
      act.error = e instanceof ApiError && e.code === 'busy' ? t('admin.plugins.check.busy') : errorMessage(e);
    } finally {
      checking = false;
    }
  }

  const newest = (g: GitHubRecord) => g.latest_version || g.latest_tag || g.version;

  const githubError = (e: unknown) => {
    if (e instanceof ApiError) {
      if (e.code === 'id_taken') return t('admin.plugins.github.id_taken', { reason: e.message });
      if (e.code === 'busy') return t('admin.plugins.github.busy');
      if (e.code === 'source_unreachable') return t('admin.plugins.github.unreachable', { reason: e.message });
      if ((e.code === 'invalid_input' || e.code === 'artifact_invalid' || e.code === 'topic_conflict') && e.message !== e.code) {
        return t('admin.plugins.github.rejected', { reason: e.message });
      }
    }
    return errorMessage(e);
  };

  // The dialog stays open (Escape included) while the install runs: it
  // shows the outcome, and the work does not stop with the dialog.
  function closeInstall() {
    if (!act.busy) gh = null;
  }

  async function installFromGitHub(e: Event) {
    e.preventDefault();
    const form = gh;
    if (!form || !form.repo.trim() || !form.trust || act.busy) return;
    form.error = '';
    act.busy = true;
    try {
      const rec = await request<GitHubRecord>('POST', '/admin/plugins/github', { repo: form.repo.trim() });
      const before = plugins.find((x) => x.id === rec.plugin_id);
      notice =
        before && before.status !== 'missing'
          ? t('admin.plugins.github.updated', { name: pname(before), previous: before.version, version: rec.version })
        : t('admin.plugins.github.installed', { name: rec.plugin_id, version: rec.version });
      gh = null;
      await load();
      void reloadPlugins();
    } catch (err) {
      form.error = githubError(err);
    } finally {
      act.busy = false;
    }
  }

  async function checkUpdate(p: AdminPlugin) {
    notice = '';
    let rec: GitHubRecord | undefined;
    if (await act.run(async () => (rec = await request<GitHubRecord>('POST', `/admin/plugins/${encodeURIComponent(p.id)}/github/check`)))) {
      notice = rec!.last_error
        ? t('admin.plugins.github.check_failed', { name: pname(p), reason: rec!.last_error })
        : rec!.update_available
          ? t('admin.plugins.github.update_found', { name: pname(p), version: newest(rec!) })
          : t('admin.plugins.github.up_to_date', { name: pname(p) });
      await load();
    }
  }

  async function update(p: AdminPlugin) {
    notice = '';
    act.error = '';
    act.busy = true;
    try {
      const rec = await request<GitHubRecord>('POST', `/admin/plugins/${encodeURIComponent(p.id)}/github/update`);
      notice =
        p.status === 'missing'
          ? t('admin.plugins.github.reinstalled', { name: pname(p), version: rec.version })
          : t('admin.plugins.github.updated', { name: pname(p), previous: p.version, version: rec.version });
      await load();
      void reloadPlugins();
    } catch (err) {
      act.error = err instanceof ApiError && err.code === 'up_to_date' ? t('admin.plugins.github.up_to_date', { name: pname(p) }) : githubError(err);
    } finally {
      act.busy = false;
    }
  }

  async function remove(p: AdminPlugin) {
    notice = '';
    if (await act.run(() => request('DELETE', `/admin/plugins/${encodeURIComponent(p.id)}`))) {
      notice = t('admin.plugins.github.removed', { name: pname(p) });
      await load();
      void reloadPlugins();
    }
  }
</script>

<svelte:head><title>{t('admin.plugins.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.plugins.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if notice}<p role="status">{notice}</p>{/if}

<div class="actions top">
  <button type="button" onclick={() => (gh = { repo: '', trust: false, error: '' })}>{t('admin.plugins.github.install_button')}</button>
  <button type="button" class="secondary" disabled={checking || act.busy} aria-busy={checking} onclick={checkAll}>{checking ? t('admin.plugins.check.running') : t('admin.plugins.check.button')}</button>
</div>
<div aria-live="polite">
  {#if checkSummary}<p role="status">{checkSummary}</p>{/if}
  {#if checkErrors.length > 0}
    <ul class="error">
      {#each checkErrors as m (m)}<li>{m}</li>{/each}
    </ul>
  {/if}
</div>

{#if loaded}
  <DataTable {columns} rows={plugins} rowKey={(p) => p.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.plugins.title')}>
    {#snippet actions(p)}
      <!-- Icon buttons: the label is in aria-label and the tooltip. -->
      {#if p.status !== 'missing'}
        {@const toggleLabel = p.enabled ? t('admin.plugins.disable') : t('admin.plugins.enable')}
        <button
          type="button"
          class="secondary icon"
          aria-label={`${toggleLabel}: ${pname(p)}`}
          title={toggleLabel}
          disabled={act.busy}
          onclick={() => (p.enabled ? confirm.ask(t('admin.plugins.confirm_disable', { name: pname(p) }), () => toggle(p), t('admin.plugins.disable')) : toggle(p))}
        ><Icon path={p.enabled ? mdiPowerOff : mdiPower} size="1.1em" /></button>
        {#if p.has_config}
          <a class="btn secondary icon" href={`/admin/plugins/${encodeURIComponent(p.id)}`} aria-label={`${t('admin.plugins.configure')}: ${pname(p)}`} title={t('admin.plugins.configure')}><Icon path={mdiCog} size="1.1em" /></a>
        {/if}
      {/if}
      {#if marketNewer[p.id]}
        {@const updateLabel = t('admin.plugins.github.update', { version: marketNewer[p.id] })}
        <a class="btn icon" href="/admin/market/installed" aria-label={`${updateLabel}: ${pname(p)}`} title={updateLabel}><Icon path={mdiDownload} size="1.1em" /></a>
      {/if}
      {#if p.github}
        <a class="btn secondary icon" href={`https://github.com/${p.github.repo}`} target="_blank" rel="noopener noreferrer" aria-label={`${t('admin.plugins.github.open')}: ${p.github.repo}`} title={t('admin.plugins.github.open')}><Icon path={mdiOpenInNew} size="1.1em" /></a>
        {#if p.github.update_available || p.status === 'missing'}
          {@const updateLabel = t('admin.plugins.github.update', { version: newest(p.github) })}
          <button type="button" class="icon" aria-label={`${updateLabel}: ${pname(p)}`} title={updateLabel} disabled={act.busy} onclick={() => update(p)}><Icon path={mdiDownload} size="1.1em" /></button>
        {:else}
          <button type="button" class="secondary icon" aria-label={`${t('admin.plugins.github.check')}: ${pname(p)}`} title={t('admin.plugins.github.check')} disabled={act.busy} onclick={() => checkUpdate(p)}><Icon path={mdiRefresh} size="1.1em" /></button>
        {/if}
        <button
          type="button"
          class="danger icon"
          aria-label={`${t('admin.plugins.github.remove')}: ${pname(p)}`}
          title={t('admin.plugins.github.remove')}
          disabled={act.busy}
          onclick={() => confirm.ask(t('admin.plugins.github.confirm_remove', { name: pname(p) }), () => remove(p), t('admin.plugins.github.remove'))}
        ><Icon path={mdiDelete} size="1.1em" /></button>
      {/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if gh}
  <Dialog title={t('admin.plugins.github.title')} oncancel={closeInstall}>
    <form onsubmit={installFromGitHub}>
      <p class="meta">{t('admin.plugins.github.hint')}</p>
      <div class="warnbox" role="note">
        <strong>{t('admin.plugins.github.warning_title')}:</strong>
        {t('admin.plugins.github.warning')}
      </div>
      <label class="field">
        <span>{t('admin.plugins.github.repo')}</span>
        <input bind:value={gh.repo} placeholder="https://github.com/owner/repo" autocomplete="off" spellcheck="false" oninput={() => gh && (gh.error = '')} />
      </label>
      <label class="field inline"><input type="checkbox" bind:checked={gh.trust} /> <span>{t('admin.plugins.github.trust')}</span></label>
      {#if gh.error}<p class="error" role="alert">{gh.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" disabled={act.busy} onclick={closeInstall}>{t('common.cancel')}</button>
        <button type="submit" disabled={!gh.repo.trim() || !gh.trust || act.busy}>{t('admin.plugins.github.install')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  /* Compact square icon buttons in the actions column. */
  .icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-sizing: border-box;
    inline-size: 2.25rem;
    block-size: 2.25rem;
    min-inline-size: 2.25rem;
    padding: 0;
    flex: none;
  }

  .top {
    margin: 0.6rem 0;
  }
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
  }
</style>
