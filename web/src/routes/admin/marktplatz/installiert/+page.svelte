<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { page } from '$app/state';
  import { ApiError, request, requestForm } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatBytes, label } from '$lib/admin/format';
  import { formatDate, locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { reloadPlugins } from '$lib/stores/app';
  import { reloadUpdates } from '$lib/updates';
  import { onMarketChanged } from '$lib/ws';
  import {
    canRollback,
    listInstalledPackages,
    listSourcesOrNone,
    marketError,
    packageHref,
    packageName,
    removePackage,
    rollbackLabel,
    rollbackPackage,
    updatePackage,
    type InstalledPackage,
    type MarketSource,
    type PackageType
  } from '$lib/market';
  import { originOf, originSortKey, type Origin } from '$lib/origin';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import FileUpload from '$lib/components/FileUpload.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import OriginBadge from '$lib/components/market/OriginBadge.svelte';
  import PackageIcon from '$lib/components/market/PackageIcon.svelte';
  import RemoveDialog from '$lib/components/market/RemoveDialog.svelte';
  import { MarketRunner, stepText } from '$lib/components/market/runner.svelte';
  import { mdiCog, mdiDelete, mdiDownload, mdiHistory, mdiOpenInNew, mdiPower, mdiPowerOff, mdiRefresh, mdiRestart } from '@mdi/js';

  /**
   * The Installiert tab of the Marktplatz: everything installed in one list —
   * plugins (also the bundled ones), widget packages and apps — with the
   * origin of each (badge), its status and what can be done: enable, set up,
   * update (from the marketplace or GitHub), roll back, remove. Filter by
   * kind (?type=plugin|widget|app, also the target of the old addresses).
   * One click per update, deliberately no "update all": there is no backup
   * before an update.
   */

  /** plugingh.Record with update_available (a plugin installed from GitHub). */
  interface GitHubRecord {
    plugin_id?: string;
    repo: string;
    tag: string;
    version?: string;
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
    /** The plugin's own logo (absent = none). */
    logo_url?: string;
    /** Set for origin "github"; status "missing": the files are gone. */
    github?: GitHubRecord;
  }

  /** widgets.Package of internal/widgets (with the origin the handler adds). */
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

  type Kind = PackageType;
  /** The kinds the filter offers (templates only show up under "all"). */
  const KINDS: Kind[] = ['plugin', 'widget', 'app'];
  const MAX_UPLOAD = 2 << 20;

  /** One line of the list: a plugin, a widget package or a package only the marketplace knows (apps). */
  interface Row {
    key: string;
    kind: Kind;
    id: string;
    name: string;
    version: string;
    /** The version an update leads to ('' without one). */
    next: string;
    origin: Origin;
    statusText: string;
    tone: 'ok' | 'problem' | 'neutral';
    error: string;
    detail: string;
    updated: number | null;
    /** Needs a look (update, failure): listed first. */
    attention: boolean;
    plugin?: AdminPlugin;
    widget?: WidgetPackage;
    market?: InstalledPackage;
    github?: GitHubRecord;
  }

  let { pollMs = 1000 }: { pollMs?: number } = $props();
  const ctl = new AbortController();
  // svelte-ignore state_referenced_locally
  const runner = new MarketRunner(ctl.signal, pollMs);
  const act = new Act();
  const confirm = new Confirmer();

  let plugins = $state<AdminPlugin[]>([]);
  let widgets = $state<WidgetPackage[]>([]);
  let market = $state<InstalledPackage[]>([]);
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let notice = $state('');
  let widgetsChanged = $state(false);
  let running = $state(''); // key of the row whose marketplace job runs
  let removing = $state<Row | null>(null);
  // The "check now" run: busy, its summary line and its failed checks.
  let checking = $state(false);
  let checkSummary = $state('');
  let checkErrors = $state<string[]>([]);

  const asked = page.url.searchParams.get('type');
  let filter = $state<Kind | ''>(KINDS.includes(asked as Kind) ? (asked as Kind) : '');

  const orNone = <T,>(p: Promise<T[]>) => p.catch(() => [] as T[]);

  async function load() {
    try {
      // Plugins are the one list the page cannot do without; widgets, the
      // marketplace and its sources only add (a core without them answers 404).
      const list = await request<{ plugins: AdminPlugin[] }>('GET', '/admin/plugins');
      const [w, m, s] = await Promise.all([
        orNone(request<{ widgets: WidgetPackage[] }>('GET', '/admin/widgets').then((r) => r.widgets ?? [])),
        orNone(listInstalledPackages()),
        orNone(listSourcesOrNone())
      ]);
      if (ctl.signal.aborted) return;
      plugins = list.plugins ?? [];
      widgets = w;
      market = m;
      sources = s;
      loadError = '';
    } catch (e) {
      if (!ctl.signal.aborted) loadError = errorMessage(e);
    }
    loaded = true;
  }

  let off: (() => void) | undefined;
  onMount(() => {
    void load();
    off = onMarketChanged(() => {
      if (!runner.busy) void load();
    });
  });
  onDestroy(() => {
    off?.();
    ctl.abort();
  });

  const stateText = (s: string) => {
    const k = `market.installed.states.${s}`;
    const v = t(k);
    return v === k ? s : v;
  };
  const time = (iso: string | null | undefined) => (iso ? Date.parse(iso) : null);
  const ghNewest = (g: GitHubRecord) => g.latest_version || g.latest_tag || g.version || '';
  const marketOf = (kind: Kind, id: string) => market.find((m) => m.type === kind && m.id === id);

  function pluginRow(p: AdminPlugin, lang: string): Row {
    const m = marketOf('plugin', p.id);
    const next = p.github?.update_available ? ghNewest(p.github) : m?.update_available ? m.update_version : '';
    const failing = p.status === 'failed' || p.status === 'missing' || !!m?.crashing || m?.state === 'failed';
    return {
      key: `plugin/${p.id}`,
      kind: 'plugin',
      id: p.id,
      name: localized(p.name, lang) || p.id,
      version: p.version,
      next,
      origin: originOf(p, sources),
      statusText: label('admin.plugins.statuses', p.status),
      tone: p.status === 'ready' ? 'ok' : failing ? 'problem' : 'neutral',
      error: p.last_error || (m?.state === 'failed' ? m.error : ''),
      detail: p.restarts_24h > 0 ? t(p.restarts_24h === 1 ? 'market.installed.restarts_one' : 'market.installed.restarts', { n: p.restarts_24h }) : '',
      updated: time(p.updated_at),
      attention: next !== '' || failing,
      plugin: p,
      market: m,
      github: p.github
    };
  }

  function widgetRow(w: WidgetPackage, lang: string): Row {
    const m = marketOf('widget', w.id);
    const next = w.github?.update_available ? ghNewest(w.github) : m?.update_available ? m.update_version : '';
    return {
      key: `widget/${w.id}`,
      kind: 'widget',
      id: w.id,
      name: localized(w.title, lang) || w.id,
      version: w.version,
      next,
      origin: originOf(w, sources),
      statusText: stateText('installed'),
      tone: 'ok',
      error: m?.state === 'failed' ? m.error : '',
      detail: t('market.installed.widget_detail', { binding: label('admin.widgets.bindings', w.binding), size: formatBytes(w.bytes), by: w.installed_by }),
      updated: time(w.installed_at),
      attention: next !== '' || m?.state === 'failed',
      widget: w,
      market: m,
      github: w.github
    };
  }

  function marketRow(m: InstalledPackage, lang: string): Row {
    const failed = m.state === 'failed';
    return {
      key: `${m.type}/${m.id}`,
      kind: m.type,
      id: m.id,
      name: packageName(m, lang),
      version: m.version,
      next: m.update_available ? m.update_version : '',
      origin: originOf({ origin: 'market', market_source: m.source }, sources),
      statusText: stateText(m.state),
      tone: failed || m.crashing ? 'problem' : m.state === 'installed' ? 'ok' : 'neutral',
      error: failed ? m.error : '',
      detail: '',
      updated: time(m.updated_at),
      attention: m.update_available || failed || m.crashing,
      market: m
    };
  }

  const rows = $derived.by((): Row[] => {
    const lang = $locale;
    const all: Row[] = [...plugins.map((p) => pluginRow(p, lang)), ...widgets.map((w) => widgetRow(w, lang))];
    const seen = new Set(all.map((r) => r.key));
    // Packages only the marketplace knows: apps, and anything the plugin or widget lists do not show.
    for (const m of market) if (!seen.has(`${m.type}/${m.id}`)) all.push(marketRow(m, lang));
    return all;
  });
  const shown = $derived(filter ? rows.filter((r) => r.kind === filter) : rows);

  const columns = [
    { key: 'name', label: t('market.installed.name'), sortable: true, value: (r: Row) => r.name },
    { key: 'kind', label: t('market.installed.type'), sortable: true, value: (r: Row) => t(`market.type.${r.kind}`) },
    { key: 'version', label: t('market.installed.version'), value: (r: Row) => r.version },
    { key: 'origin', label: t('market.origin.column'), sortable: true, sortValue: (r: Row) => originSortKey(r.origin) },
    {
      key: 'status',
      label: t('market.installed.status'),
      sortable: true,
      value: (r: Row) => r.statusText,
      // Needing attention first (an update, a failure), then by name.
      sortValue: (r: Row) => [r.attention ? 0 : 1, r.name.toLocaleLowerCase($locale)]
    },
    { key: 'updated', label: t('market.installed.updated'), sortable: true, value: (r: Row) => (r.updated ? formatDate(new Date(r.updated)) : ''), sortValue: (r: Row) => r.updated }
  ];

  // --- plugins: enable, disable ---
  async function toggle(p: AdminPlugin) {
    const ok = await act.run(() => request('POST', `/admin/plugins/${encodeURIComponent(p.id)}/${p.enabled ? 'disable' : 'enable'}`));
    if (ok) {
      await load();
      void reloadPlugins();
    }
  }

  async function restartPlugin(p: AdminPlugin) {
    if (await act.run(() => request('POST', `/admin/plugins/${encodeURIComponent(p.id)}/restart`))) await load();
  }

  // --- the marketplace's jobs (update, roll back, remove) ---
  async function runJob(r: Row, start: () => Promise<string>) {
    running = r.key;
    notice = '';
    const ok = await runner.run(start);
    running = '';
    if (ctl.signal.aborted) return;
    await load();
    void reloadUpdates($locale);
    if (ok && r.kind === 'plugin') void reloadPlugins();
  }

  // --- GitHub: check, update, remove ---
  const githubError = (e: unknown, kind: 'plugin' | 'widget') => {
    const ns = kind === 'plugin' ? 'admin.plugins.github' : 'admin.widgets.github';
    if (e instanceof ApiError) {
      if (e.code === 'id_taken') return t('admin.plugins.github.id_taken', { reason: e.message });
      if (e.code === 'busy') return t('admin.plugins.github.busy');
      if (e.code === 'source_unreachable') return t(`${ns}.unreachable`, { reason: e.message });
      if ((e.code === 'invalid_input' || e.code === 'artifact_invalid' || e.code === 'topic_conflict') && e.message !== e.code) return t(`${ns}.rejected`, { reason: e.message });
    }
    return errorMessage(e);
  };
  const base = (r: Row) => `/admin/${r.kind === 'plugin' ? 'plugins' : 'widgets'}/${encodeURIComponent(r.id)}`;
  const ns = (r: Row) => (r.kind === 'plugin' ? 'admin.plugins.github' : 'admin.widgets.github');

  async function checkUpdate(r: Row) {
    notice = '';
    let rec: GitHubRecord | undefined;
    if (await act.run(async () => (rec = await request<GitHubRecord>('POST', `${base(r)}/github/check`)))) {
      notice = rec!.last_error
        ? t(`${ns(r)}.check_failed`, { name: r.name, reason: rec!.last_error })
        : rec!.update_available
          ? t(`${ns(r)}.update_found`, { name: r.name, version: ghNewest(rec!) })
          : t(`${ns(r)}.up_to_date`, { name: r.name });
      await load();
    }
  }

  async function updateGitHub(r: Row) {
    notice = '';
    act.error = '';
    act.busy = true;
    try {
      const rec = await request<GitHubRecord & { version: string }>('POST', `${base(r)}/github/update`);
      notice =
        r.plugin?.status === 'missing'
          ? t('admin.plugins.github.reinstalled', { name: r.name, version: rec.version })
          : t(r.kind === 'plugin' ? 'admin.plugins.github.updated' : 'admin.widgets.updated', { name: r.name, previous: r.version, version: rec.version });
      if (r.kind === 'widget') widgetsChanged = true;
      await load();
      if (r.kind === 'plugin') void reloadPlugins();
      void reloadUpdates($locale);
    } catch (err) {
      act.error = err instanceof ApiError && err.code === 'up_to_date' ? t(`${ns(r)}.up_to_date`, { name: r.name }) : githubError(err, r.kind as 'plugin' | 'widget');
    } finally {
      act.busy = false;
    }
  }

  /** Removes a GitHub or uploaded package (DELETE /admin/plugins|widgets/<id>); the marketplace's own go through its job. */
  async function removeLocal(r: Row) {
    notice = '';
    if (await act.run(() => request('DELETE', base(r)))) {
      notice = r.kind === 'plugin' ? t('admin.plugins.github.removed', { name: r.name }) : t('admin.widgets.removed', { name: r.name });
      if (r.kind === 'widget') widgetsChanged = true;
      await load();
      if (r.kind === 'plugin') void reloadPlugins();
      void reloadUpdates($locale);
    }
  }
  const confirmRemoveLocal = (r: Row) =>
    confirm.ask(r.kind === 'plugin' ? t('admin.plugins.github.confirm_remove', { name: r.name }) : t('admin.widgets.confirm_remove', { name: r.name }), () => removeLocal(r), t('admin.plugins.github.remove'));

  // --- look for updates of everything now ---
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

  // --- install from GitHub (a dialog) ---
  let gh = $state<null | { kind: 'plugin' | 'widget'; repo: string; trust: boolean; error: string }>(null);
  // The dialog stays open (Escape included) while the install runs: it shows the outcome, and the work does not stop with the dialog.
  const closeInstall = () => {
    if (!act.busy) gh = null;
  };

  async function installFromGitHub(e: Event | null, replace = false) {
    e?.preventDefault();
    const form = gh;
    if (!form || !form.repo.trim() || !form.trust || act.busy) return;
    form.error = '';
    notice = '';
    act.busy = true;
    try {
      if (form.kind === 'plugin') {
        const rec = await request<GitHubRecord & { plugin_id: string; version: string }>('POST', '/admin/plugins/github', { repo: form.repo.trim() });
        const before = plugins.find((x) => x.id === rec.plugin_id);
        notice =
          before && before.status !== 'missing'
            ? t('admin.plugins.github.updated', { name: localized(before.name, $locale) || before.id, previous: before.version, version: rec.version })
            : t('admin.plugins.github.installed', { name: rec.plugin_id, version: rec.version });
        void reloadPlugins();
      } else {
        const w = await request<WidgetPackage>('POST', '/admin/widgets/github', { repo: form.repo.trim(), replace });
        const before = widgets.find((x) => x.id === w.id);
        const name = localized(w.title, $locale) || w.id;
        notice = before ? t('admin.widgets.updated', { name, previous: before.version, version: w.version }) : t('admin.widgets.installed', { name, version: w.version });
        widgetsChanged = true;
      }
      gh = null;
      await load();
      void reloadUpdates($locale);
    } catch (err) {
      if (form.kind === 'widget' && err instanceof ApiError && err.code === 'id_taken') {
        // The release's package is installed from elsewhere: replace only on request.
        act.busy = false;
        confirm.ask(t('admin.widgets.github.confirm_replace'), () => installFromGitHub(null, true), t('admin.widgets.github.replace'));
        return;
      }
      form.error = githubError(err, form.kind);
    } finally {
      act.busy = false;
    }
  }

  // --- upload a widget package (a dialog) ---
  let upload = $state<null | { file: File | null; error: string }>(null);
  const closeUpload = () => {
    if (!act.busy) upload = null;
  };

  async function uploadWidget(e: Event) {
    e.preventDefault();
    const form = upload;
    if (!form?.file || act.busy) return;
    form.error = '';
    notice = '';
    act.busy = true;
    try {
      const body = new FormData();
      body.append('package', form.file, form.file.name);
      const w = await requestForm<WidgetPackage>('POST', '/admin/widgets', body);
      const before = widgets.find((x) => x.id === w.id);
      const name = localized(w.title, $locale) || w.id;
      notice = before ? t('admin.widgets.updated', { name, previous: before.version, version: w.version }) : t('admin.widgets.installed', { name, version: w.version });
      widgetsChanged = true;
      upload = null;
      await load();
    } catch (err) {
      form.error =
        err instanceof ApiError && err.code === 'invalid_input' && err.message !== err.code
          ? t('admin.widgets.rejected', { reason: err.message })
          : err instanceof ApiError && err.code === 'too_large'
            ? t('admin.widgets.too_large')
            : errorMessage(err);
    } finally {
      act.busy = false;
    }
  }

  const iconAttrs = (text: string, name: string) => ({ 'aria-label': `${text}: ${name}`, title: text });
</script>

<svelte:head><title>{t('market.title')} · {t('market.tabs.installed')}</title></svelte:head>

<div class="head">
  <label class="field kind">
    <span>{t('market.installed.kind')}</span>
    <select bind:value={filter}>
      <option value="">{t('market.installed.all')}</option>
      {#each KINDS as k (k)}<option value={k}>{t(`market.installed.${k}`)}</option>{/each}
    </select>
  </label>
  <div class="actions">
    <button type="button" class="secondary" disabled={checking || act.busy} aria-busy={checking} onclick={checkAll}>{checking ? t('admin.plugins.check.running') : t('admin.plugins.check.button')}</button>
    <button type="button" class="secondary" onclick={() => (upload = { file: null, error: '' })}>{t('market.installed.upload_button')}</button>
    <button type="button" onclick={() => (gh = { kind: 'plugin', repo: '', trust: false, error: '' })}>{t('admin.plugins.github.install_button')}</button>
  </div>
</div>
<p class="meta intro">{t('market.installed.one_by_one')}</p>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if runner.error}<p class="error" role="alert">{runner.error}</p>{/if}
{#if notice}<p role="status">{notice}{#if widgetsChanged}{' '}{t('admin.widgets.reload_hint')}{/if}</p>{/if}
<div aria-live="polite">
  {#if checkSummary}<p role="status">{checkSummary}</p>{/if}
  {#if checkErrors.length > 0}
    <ul class="error">
      {#each checkErrors as m (m)}<li>{m}</li>{/each}
    </ul>
  {/if}
</div>

{#if loaded}
  <DataTable columns={columns} rows={shown} filtered={filter !== ''} onreset={() => (filter = '')} rowKey={(r) => r.key} defaultSort={{ key: 'status', dir: 'asc' }} caption={t('market.installed.list')} empty={t('market.installed.empty')}>
    {#snippet cell(r, col, text)}
      {#if col.key === 'name'}
        <span class="name">
          <PackageIcon src={r.market?.icon ?? ''} logo={r.plugin?.logo_url ?? ''} type={r.kind} size={1.75} />
          <span class="name-text">
            {#if r.market}<a href={packageHref(r.market)}>{text}</a>{:else}{text}{/if}
            {#if r.detail}<span class="meta block">{r.detail}</span>{/if}
          </span>
        </span>
      {:else if col.key === 'version'}
        {r.next ? `${text} → ${r.next}` : text}
      {:else if col.key === 'origin'}
        <OriginBadge origin={r.origin} type={r.kind === 'widget' ? 'widget' : r.kind === 'app' ? 'app' : 'plugin'} />
      {:else if col.key === 'status'}
        <span class="badges">
          <Badge {text} tone={r.tone} />
          {#if r.next}<Badge tone="accent" text={t('market.status.update')} />{/if}
          {#if r.market?.crashing}<Badge tone="problem" text={t('market.installed.crashing')} />{/if}
        </span>
        {#if r.market?.crashing}<span class="meta block">{t('market.installed.crashing_hint')}</span>{/if}
        {#if r.error}<span class="error block">{r.error}</span>{/if}
        {#if running === r.key}<span class="meta block" role="status">{t('market.job.running', { step: stepText(runner.step) })}</span>{/if}
      {:else}
        {text}
      {/if}
    {/snippet}
    {#snippet actions(r)}
      <!-- Icon buttons: the label is in aria-label and the tooltip. -->
      {@const busy = act.busy || runner.busy}
      {#if r.plugin && r.plugin.status !== 'missing'}
        {@const p = r.plugin}
        {@const toggleLabel = p.enabled ? t('admin.plugins.disable') : t('admin.plugins.enable')}
        <button
          type="button"
          class="secondary icon"
          {...iconAttrs(toggleLabel, r.name)}
          disabled={busy}
          onclick={() => (p.enabled ? confirm.ask(t('admin.plugins.confirm_disable', { name: r.name }), () => toggle(p), t('admin.plugins.disable')) : toggle(p))}
        ><Icon path={p.enabled ? mdiPowerOff : mdiPower} size="1.1em" /></button>
        {#if p.enabled}
          <button
            type="button"
            class="secondary icon"
            {...iconAttrs(t('admin.plugins.restart'), r.name)}
            disabled={busy}
            onclick={() => confirm.ask(t('admin.plugins.confirm_restart', { name: r.name }), () => restartPlugin(p), t('admin.plugins.restart'))}
          ><Icon path={mdiRestart} size="1.1em" /></button>
        {/if}
        {#if p.has_config}
          <a class="btn secondary icon" href={`/admin/plugins/${encodeURIComponent(p.id)}`} {...iconAttrs(t('admin.plugins.configure'), r.name)}><Icon path={mdiCog} size="1.1em" /></a>
        {/if}
      {/if}
      {#if r.github}
        {@const g = r.github}
        <a class="btn secondary icon" href={`https://github.com/${g.repo}`} target="_blank" rel="noopener noreferrer" aria-label={`${t('admin.plugins.github.open')}: ${g.repo}`} title={t('admin.plugins.github.open')}><Icon path={mdiOpenInNew} size="1.1em" /></a>
        {#if g.update_available || r.plugin?.status === 'missing'}
          {@const updateLabel = t('admin.plugins.github.update', { version: ghNewest(g) })}
          <button type="button" class="icon" {...iconAttrs(updateLabel, r.name)} disabled={busy} onclick={() => updateGitHub(r)}><Icon path={mdiDownload} size="1.1em" /></button>
        {:else}
          <button type="button" class="secondary icon" {...iconAttrs(t('admin.plugins.github.check'), r.name)} disabled={busy} onclick={() => checkUpdate(r)}><Icon path={mdiRefresh} size="1.1em" /></button>
        {/if}
        <button type="button" class="danger icon" {...iconAttrs(t('admin.plugins.github.remove'), r.name)} disabled={busy} onclick={() => confirmRemoveLocal(r)}><Icon path={mdiDelete} size="1.1em" /></button>
      {:else if r.market && r.origin.kind !== 'manual' && r.origin.kind !== 'builtin'}
        {@const m = r.market}
        {#if m.update_available}
          {@const updateLabel = t('market.actions.update_to', { version: m.update_version })}
          <button type="button" class="icon" {...iconAttrs(updateLabel, r.name)} disabled={busy} onclick={() => runJob(r, () => updatePackage(m.type, m.id, m.update_version))}><Icon path={mdiDownload} size="1.1em" /></button>
        {/if}
        {#if canRollback(m)}
          <button type="button" class="icon" class:secondary={!m.crashing} {...iconAttrs(rollbackLabel(m), r.name)} disabled={busy} onclick={() => runJob(r, () => rollbackPackage(m.type, m.id))}><Icon path={mdiHistory} size="1.1em" /></button>
        {/if}
        <button type="button" class="danger icon" {...iconAttrs(t('market.actions.remove'), r.name)} disabled={busy} onclick={() => (removing = r)}><Icon path={mdiDelete} size="1.1em" /></button>
      {:else if r.widget && r.origin.kind === 'manual'}
        <button type="button" class="danger icon" {...iconAttrs(t('admin.widgets.remove'), r.name)} disabled={busy} onclick={() => confirmRemoveLocal(r)}><Icon path={mdiDelete} size="1.1em" /></button>
      {/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if removing}
  {@const r = removing}
  <RemoveDialog
    name={r.name}
    type={r.kind}
    onconfirm={(purge) => {
      const target = r; // before the dialog (and its @const) goes
      removing = null;
      void runJob(target, () => removePackage(target.kind, target.id, purge));
    }}
    oncancel={() => (removing = null)}
  />
{/if}

{#if gh}
  <Dialog title={t('market.installed.github_title')} oncancel={closeInstall}>
    <form onsubmit={installFromGitHub}>
      <label class="field">
        <span>{t('market.installed.github_type')}</span>
        <select bind:value={gh.kind} disabled={act.busy}>
          <option value="plugin">{t('market.installed.github_plugin')}</option>
          <option value="widget">{t('market.installed.github_widget')}</option>
        </select>
      </label>
      <p class="meta">{t(gh.kind === 'plugin' ? 'admin.plugins.github.hint' : 'admin.widgets.github.hint')}</p>
      <div class="warnbox" role="note">
        <strong>{t('admin.plugins.github.warning_title')}:</strong>
        {t(gh.kind === 'plugin' ? 'admin.plugins.github.warning' : 'admin.widgets.warning')}
      </div>
      <label class="field">
        <span>{t('admin.plugins.github.repo')}</span>
        <input bind:value={gh.repo} placeholder="https://github.com/owner/repo" autocomplete="off" spellcheck="false" oninput={() => gh && (gh.error = '')} />
      </label>
      <label class="field inline"><input type="checkbox" bind:checked={gh.trust} /> <span>{t(gh.kind === 'plugin' ? 'admin.plugins.github.trust' : 'market.installed.trust_widget')}</span></label>
      {#if gh.error}<p class="error" role="alert">{gh.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" disabled={act.busy} onclick={closeInstall}>{t('common.cancel')}</button>
        <button type="submit" disabled={!gh.repo.trim() || !gh.trust || act.busy}>{t('admin.plugins.github.install')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if upload}
  <Dialog title={t('admin.widgets.upload')} oncancel={closeUpload}>
    <form onsubmit={uploadWidget}>
      <p class="meta">{t('admin.widgets.upload_hint')}</p>
      <div class="warnbox" role="note">
        <strong>{t('admin.widgets.warning_title')}:</strong>
        {t('admin.widgets.warning')}
      </div>
      <FileUpload
        label={t('admin.widgets.file')}
        accept=".zip,application/zip"
        maxBytes={MAX_UPLOAD}
        tooLarge={t('admin.widgets.too_large')}
        bind:file={upload.file}
        onchange={() => upload && (upload.error = '')}
      />
      {#if upload.error}<p class="error" role="alert">{upload.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" disabled={act.busy} onclick={closeUpload}>{t('common.cancel')}</button>
        <button type="submit" disabled={!upload.file || act.busy}>{t('admin.widgets.install')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    justify-content: space-between;
    gap: var(--space-3);
    margin-bottom: var(--space-2);
  }
  .kind {
    min-width: 12rem;
  }
  .intro {
    margin: 0 0 var(--space-3);
  }
  .name {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: 600;
  }
  .name-text {
    display: inline-flex;
    flex-direction: column;
  }
  .badges {
    display: inline-flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .block {
    display: block;
    margin-top: var(--space-1);
    font-weight: 400;
  }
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
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
  }
</style>
