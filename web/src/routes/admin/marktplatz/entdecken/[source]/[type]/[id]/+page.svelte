<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { page } from '$app/state';
  import { ApiError, request } from '$lib/api';
  import { formatDate, locale, t } from '$lib/i18n';
  import { localized } from '$lib/plugins';
  import { reloadPlugins } from '$lib/stores/app';
  import { onMarketChanged } from '$lib/ws';
  import {
    canRollback,
    getPackage,
    installPackage,
    listPackages,
    listSourcesOrNone,
    marketError,
    packageHref,
    packageName,
    packageStatus,
    removePackage,
    safeHttpUrl,
    safeMediaUrl,
    rollbackPackage,
    rollbackLabel,
    updatePackage,
    type MarketPackage,
    type MarketSource,
    type PackageRef,
    type PackageVersion
  } from '$lib/market';
  import Badge from '$lib/components/market/Badge.svelte';
  import OriginBadge from '$lib/components/market/OriginBadge.svelte';
  import { originOf } from '$lib/origin';
  import InstallConfirm from '$lib/components/market/InstallConfirm.svelte';
  import PackageIcon from '$lib/components/market/PackageIcon.svelte';
  import RemoveDialog from '$lib/components/market/RemoveDialog.svelte';
  import Stars from '$lib/components/market/Stars.svelte';
  import StatusBadge from '$lib/components/market/StatusBadge.svelte';
  import { MarketRunner, stepText } from '$lib/components/market/runner.svelte';

  /**
   * A package of one source: description, screenshots, versions with
   * changes, author, licence, homepage, source with key ID, rating (of the
   * source) and dependencies (missing ones linked); install (plugins after
   * a confirmation of what they bring), update, back, remove.
   */
  const ctl = new AbortController();
  const runner = new MarketRunner(ctl.signal);
  let pkg = $state<MarketPackage | null>(null);
  let catalog = $state<MarketPackage[]>([]);
  let localIds = $state<{ plugin: Set<string>; widget: Set<string> }>({ plugin: new Set(), widget: new Set() });
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let notFound = $state(false);
  let error = $state('');
  let notice = $state('');
  let confirming = $state(false);
  let removing = $state(false);

  const params = $derived({ source: page.params.source ?? '', type: page.params.type ?? '', id: page.params.id ?? '' });

  // A dependency link leads to another package on this same route: the
  // page loads again for the new route, and a late answer for the previous
  // package is dropped (seq).
  let seq = 0;
  async function load() {
    const mine = ++seq;
    const at = params;
    const stale = () => ctl.signal.aborted || mine !== seq;
    try {
      const p = await getPackage(at.source, at.type, at.id);
      if (stale()) return;
      pkg = p;
      void listSourcesOrNone().then((s) => !stale() && (sources = s)).catch(() => {}); // only for the origin badge
      notFound = false;
      error = '';
      if (p.requires.length > 0) await loadDeps(stale);
    } catch (e) {
      if (stale()) return;
      if (e instanceof ApiError && e.status === 404) notFound = true;
      else error = marketError(e);
    }
    loaded = true;
  }

  // Dependencies: in a source (installed or not), or present on the platform (bundled plugin, uploaded widget).
  async function loadDeps(stale: () => boolean) {
    const [list, plugins, widgets] = await Promise.all([
      listPackages().catch(() => [] as MarketPackage[]),
      request<{ plugins: { id: string }[] }>('GET', '/admin/plugins').then((r) => r.plugins).catch(() => []),
      request<{ widgets: { id: string }[] }>('GET', '/admin/widgets').then((r) => r.widgets).catch(() => [])
    ]);
    if (stale()) return;
    catalog = list;
    localIds = { plugin: new Set(plugins.map((p) => p.id)), widget: new Set(widgets.map((w) => w.id)) };
  }

  // Each package (route) starts from scratch.
  $effect(() => {
    void params.source, params.type, params.id;
    pkg = null;
    catalog = [];
    loaded = false;
    notFound = false;
    error = '';
    notice = '';
    confirming = false;
    removing = false;
    untrack(() => void load());
  });
  let off: (() => void) | undefined;
  onMount(() => {
    off = onMarketChanged(() => {
      if (!runner.busy) void load();
    });
  });
  onDestroy(() => {
    off?.();
    ctl.abort();
  });

  type DepState = { ref: PackageRef; state: 'installed' | 'missing' | 'unknown'; href?: string; name: string };
  const deps = $derived.by((): DepState[] =>
    (pkg?.requires ?? []).map((ref) => {
      const inSource = catalog.filter((c) => c.type === ref.type && c.id === ref.id);
      const name = inSource[0] ? packageName(inSource[0], $locale) : ref.id;
      const local = (ref.type === 'plugin' || ref.type === 'widget') && localIds[ref.type].has(ref.id);
      if (local || inSource.some((c) => c.installed)) return { ref, state: 'installed', name };
      // Prefer the package's own source for the link.
      const offer = inSource.find((c) => c.source === pkg?.source) ?? inSource[0];
      return offer ? { ref, state: 'missing', href: packageHref(offer), name } : { ref, state: 'unknown', name };
    })
  );

  const name = $derived(pkg ? packageName(pkg, $locale) : '');
  // Publisher links and images: http(s) links and the core's media route only.
  const homepage = $derived(safeHttpUrl(pkg?.homepage));
  const ratingUrl = $derived(safeHttpUrl(pkg?.rating?.url));
  const screenshots = $derived((pkg?.screenshots ?? []).map(safeMediaUrl).filter((u): u is string => !!u));
  const status = $derived(pkg ? packageStatus(pkg) : null);
  const installed = $derived(pkg?.installed ?? null);
  const reasonText = (v: PackageVersion | MarketPackage['latest'], reason: string) =>
    reason ? t(`market.reasons.${reason}`, { version: v.min_platform }) : '';
  const released = (d: string) => (d ? t('market.detail.released', { date: formatDate(new Date(d), { dateStyle: 'medium' }) }) : '');

  async function after(ok: boolean) {
    if (!ok) return;
    notice = t('market.job.done');
    await load();
    if (pkg?.type === 'plugin') void reloadPlugins();
  }

  async function install() {
    const p = pkg;
    if (!p) return;
    confirming = false;
    notice = '';
    const ok = await runner.run(() => installPackage(p.source, p.type, p.id, p.latest.version));
    await after(ok);
    if (ok && p.type === 'plugin') notice = t('market.job.plugin_disabled');
  }
  const startInstall = () => (pkg?.type === 'plugin' ? (confirming = true) : void install());

  async function update() {
    const p = pkg;
    if (!p) return;
    notice = '';
    await after(await runner.run(() => updatePackage(p.type, p.id, p.update_version)));
  }
  async function rollback() {
    const p = pkg;
    if (!p) return;
    notice = '';
    await after(await runner.run(() => rollbackPackage(p.type, p.id)));
  }
  async function remove(purge: boolean) {
    const p = pkg;
    if (!p) return;
    removing = false;
    notice = '';
    await after(await runner.run(() => removePackage(p.type, p.id, purge)));
  }
</script>

<svelte:head><title>{name || t('market.title')}</title></svelte:head>

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if notFound}
  <h1 class="page-title">{t('hub.not_found_title')}</h1>
  <p>{t('market.detail.not_found')}</p>
{:else if error && !pkg}
  <p class="error" role="alert">{error}</p>
{:else if pkg}
  <div class="page-head">
    <div class="ident">
      <PackageIcon src={pkg.icon} type={pkg.type} size={3.25} />
      <div class="ident-text">
        <h1 class="page-title">{name}</h1>
        <p class="meta sub">
          <span>{[t(`market.type.${pkg.type}`), pkg.latest.version, pkg.author].filter(Boolean).join(' · ')}</span>
          <StatusBadge {status} />
          <OriginBadge origin={originOf({ origin: 'market', market_source: pkg.source }, sources)} type={pkg.type === 'widget' || pkg.type === 'app' ? pkg.type : 'plugin'} />
        </p>
      </div>
    </div>
    <div class="actions">
      {#if installed}
        {#if pkg.update_available}
          <button type="button" disabled={runner.busy} onclick={update}>{t('market.actions.update_to', { version: pkg.update_version })}</button>
        {/if}
        {#if canRollback({ type: pkg.type, previous_version: installed.previous_version })}
          <button type="button" class="secondary" disabled={runner.busy} onclick={rollback}>{rollbackLabel(installed)}</button>
        {/if}
        <button type="button" class="danger" disabled={runner.busy} onclick={() => (removing = true)}>{t('market.actions.remove')}</button>
      {:else}
        <button type="button" disabled={runner.busy || !pkg.compatible} onclick={startInstall}>{t('market.actions.install')}</button>
      {/if}
    </div>
  </div>

  {#if runner.busy}<p class="meta" role="status">{t('market.job.running', { step: stepText(runner.step) })}</p>{/if}
  {#if runner.error}<p class="error" role="alert">{runner.error}</p>{/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="notice" role="status">{notice}</p>{/if}
  {#if installed?.state === 'failed' && installed.error}<p class="error">{installed.error}</p>{/if}
  {#if !pkg.compatible}<p class="hint warn">{reasonText(pkg.latest, pkg.incompatible)}</p>{/if}
  {#if pkg.insecure_http}<p class="hint">{t('market.detail.insecure')}</p>{/if}
  {#if pkg.type === 'app'}<p class="hint">{t('market.detail.app_hint')}</p>{/if}

  <div class="layout">
    <div class="main">
      {#if localized(pkg.description ?? undefined, $locale) || localized(pkg.summary ?? undefined, $locale)}
        <section class="card">
          <h2 class="section-label">{t('market.detail.about')}</h2>
          <p class="text">{localized(pkg.description ?? undefined, $locale) || localized(pkg.summary ?? undefined, $locale)}</p>
        </section>
      {/if}

      {#if screenshots.length > 0}
        <section class="card">
          <h2 class="section-label">{t('market.detail.screenshots')}</h2>
          <ul class="shots">
            {#each screenshots as src, i (src)}
              <li>
                <a href={src} target="_blank" rel="noopener noreferrer">
                  <img {src} alt={t('market.detail.screenshot', { n: i + 1 })} loading="lazy" />
                </a>
              </li>
            {/each}
          </ul>
        </section>
      {/if}

      <section class="card">
        <h2 class="section-label">{t('market.detail.versions')}</h2>
        <ol class="versions">
          {#each pkg.versions ?? [pkg.latest] as v (v.version)}
            <li>
              <div class="vhead">
                <strong>{v.version}</strong>
                <span class="meta">{released(v.released)}</span>
                {#if installed?.version === v.version}<Badge tone="ok" text={t('market.detail.current')} />{/if}
                {#if !v.compatible}<Badge tone="warn" text={t('market.status.incompatible')} />{/if}
              </div>
              {#if !v.compatible}<p class="meta">{reasonText(v, v.incompatible)}</p>{/if}
              {#if localized(v.changelog ?? undefined, $locale)}<p class="text changes">{localized(v.changelog ?? undefined, $locale)}</p>{/if}
            </li>
          {/each}
        </ol>
      </section>
    </div>

    <aside class="card side" aria-label={t('market.detail.details')}>
      <dl>
        {#if installed}
          <dt>{t('market.installed.status')}</dt>
          <dd>
            {t('market.detail.installed_version', { version: installed.version })}
            {#if installed.previous_version}<br /><span class="meta">{t('market.detail.previous_version', { version: installed.previous_version })}</span>{/if}
          </dd>
        {/if}
        <dt>{t('market.detail.source')}</dt>
        <dd>{pkg.source_name}<br /><span class="meta">{t('market.detail.key_id')}: <code>{pkg.source_key_id}</code></span></dd>
        <dt>{t('market.rating_by', { source: pkg.source_name })}</dt>
        <dd>
          <Stars rating={pkg.rating} />
          {#if ratingUrl}<br /><a href={ratingUrl} target="_blank" rel="noopener noreferrer">{ratingUrl}</a>{/if}
        </dd>
        {#if pkg.author}<dt>{t('market.detail.author')}</dt><dd>{pkg.author}</dd>{/if}
        {#if pkg.license}<dt>{t('market.detail.license')}</dt><dd>{pkg.license}</dd>{/if}
        {#if homepage}
          <dt>{t('market.detail.homepage')}</dt>
          <dd><a href={homepage} target="_blank" rel="noopener noreferrer">{homepage}</a></dd>
        {/if}
        <dt>{t('market.detail.requires')}</dt>
        <dd>
          {#if deps.length === 0}{t('market.detail.requires_none')}{:else}
            <ul class="deps">
              {#each deps as d (`${d.ref.type}/${d.ref.id}`)}
                <li>
                  {#if d.href}<a href={d.href}>{d.name}</a>{:else}{d.name}{/if}
                  <span class="meta">({t(`market.type.${d.ref.type}`)})</span>
                  <Badge
                    tone={d.state === 'installed' ? 'ok' : d.state === 'missing' ? 'warn' : 'problem'}
                    text={t(`market.detail.dep_${d.state}`)}
                  />
                </li>
              {/each}
            </ul>
          {/if}
        </dd>
      </dl>
    </aside>
  </div>
{/if}

{#if confirming && pkg}
  <InstallConfirm {pkg} version={pkg.latest.version} onconfirm={install} oncancel={() => (confirming = false)} />
{/if}
{#if removing && pkg}
  <RemoveDialog {name} type={pkg.type} onconfirm={remove} oncancel={() => (removing = false)} />
{/if}

<style>
  .ident {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-width: 0;
  }
  .ident-text {
    min-width: 0;
  }
  .ident .page-title {
    min-height: 0;
  }
  .sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    margin: var(--space-1) 0 0;
  }
  .hint,
  .notice {
    margin: 0 0 var(--space-3);
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-m);
    background: var(--color-surface);
    border: 1px solid var(--color-border-subtle);
    font-size: var(--font-size-s);
  }
  .hint.warn {
    background: color-mix(in srgb, var(--color-warn) 10%, transparent);
  }
  .notice {
    background: var(--color-accent-soft);
  }
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(15rem, 20rem);
    gap: var(--space-4);
    align-items: start;
  }
  @media (max-width: 900px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .main {
    display: grid;
    gap: var(--space-4);
    min-width: 0;
  }
  .text {
    margin: 0;
    white-space: pre-line;
  }
  .shots {
    list-style: none;
    margin: 0;
    padding: 0 0 var(--space-1);
    display: flex;
    gap: var(--space-3);
    overflow-x: auto;
    scroll-snap-type: x mandatory;
  }
  .shots li {
    flex: none;
    scroll-snap-align: start;
  }
  .shots img {
    display: block;
    height: 12rem;
    width: auto;
    max-width: 80vw;
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border-subtle);
  }
  .versions {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-3);
  }
  .versions li + li {
    padding-top: var(--space-3);
    border-top: 1px solid var(--color-border-subtle);
  }
  .vhead {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  .changes {
    margin-top: var(--space-1);
    font-size: var(--font-size-s);
  }
  .side dl {
    margin: 0;
    display: grid;
    gap: var(--space-1);
  }
  .side dt {
    font-size: var(--font-size-xs);
    font-weight: 650;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .side dd {
    margin: 0 0 var(--space-3);
    overflow-wrap: anywhere;
  }
  .deps {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
</style>
