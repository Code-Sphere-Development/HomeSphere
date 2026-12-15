<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
    appAction,
    appLogs,
    followJob,
    getSupervisor,
    installApp,
    listInstalled,
    removeInstalled,
    type AppAction,
    type InstalledApp,
    type SupervisorInfo
  } from '$lib/apps';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ActionMenu from '$lib/components/admin/ActionMenu.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /** The "Installieren" section of the apps page: catalog, installed apps, jobs and logs. */
  let { onchange, pollMs = 1000 }: { onchange?: () => void | Promise<void>; pollMs?: number } = $props();

  // Aborted on destroy: no polling, reload or onchange after unmount.
  const ctl = new AbortController();
  const alive = () => !ctl.signal.aborted;
  let ticker: ReturnType<typeof setInterval> | undefined;
  onDestroy(() => {
    ctl.abort();
    clearInterval(ticker);
  });

  let info = $state<SupervisorInfo | null>(null);
  let installed = $state<InstalledApp[]>([]);
  let loaded = $state(false);
  let error = $state('');
  // Running jobs by catalog id; the value is the current step.
  let jobs = $state<Record<string, string>>({});

  const catalog = $derived(
    [...(info?.catalog ?? [])].sort((a, b) => a.name.localeCompare(b.name, $locale) || a.id.localeCompare(b.id))
  );
  const installedIds = $derived(new Set(installed.map((i) => i.catalog_id)));

  async function reload() {
    try {
      const list = info ? await listInstalled() : [];
      if (alive()) installed = list;
    } catch (e) {
      if (alive()) error = errorMessage(e);
    }
  }

  onMount(async () => {
    try {
      info = await getSupervisor();
      await reload();
    } catch (e) {
      if (alive()) error = errorMessage(e);
    }
    loaded = true;
    // After a page reload a job may still run (updating): its id is not known,
    // so the installed list is refreshed every 2 s while any app is updating.
    if (!alive()) return;
    let pending = false;
    ticker = setInterval(async () => {
      const before = installed.filter((a) => a.updating).map((a) => a.catalog_id);
      if (pending || before.length === 0 || Object.keys(jobs).length > 0) return;
      pending = true;
      try {
        await reload();
      } finally {
        pending = false;
      }
      // An update that ended meanwhile also changes the parent's apps table.
      if (alive() && before.some((id) => !installed.find((a) => a.catalog_id === id)?.updating)) await onchange?.();
    }, 2000);
  });

  /** Follows a job every second until it ends, then reloads both lists. */
  async function track(catalogId: string, jobId: string) {
    jobs[catalogId] = t('admin.apps.install.job_step_default');
    try {
      const j = await followJob(jobId, (u) => (jobs[catalogId] = u.step || t('admin.apps.install.job_step_default')), pollMs, ctl.signal);
      if (j?.state === 'failed') error = t('admin.apps.install.job_failed', { error: j.error ?? '' });
    } catch (e) {
      if (alive()) error = errorMessage(e);
    }
    if (!alive()) return;
    delete jobs[catalogId];
    await reload();
    if (alive()) await onchange?.();
  }

  async function start(catalogId: string, call: () => Promise<string | null>) {
    error = '';
    try {
      const id = await call();
      if (!alive()) return;
      if (id) await track(catalogId, id);
      else {
        // An orphaned record only: already gone.
        await reload();
        if (alive()) await onchange?.();
      }
    } catch (e) {
      if (alive()) error = errorMessage(e);
    }
  }

  const install = (id: string) => start(id, () => installApp(id));
  const run = (id: string, action: AppAction) => start(id, () => appAction(id, action));

  // Remove dialog.
  let removing = $state<InstalledApp | null>(null);
  let deleteData = $state(false);
  const askRemove = (a: InstalledApp) => ((deleteData = false), (removing = a));
  async function confirmRemove() {
    const a = removing;
    if (!a) return;
    removing = null;
    await start(a.catalog_id, () => removeInstalled(a.catalog_id, deleteData));
  }

  // Log viewer: plain text, never HTML.
  let logsFor = $state<InstalledApp | null>(null);
  let lines = $state<string[]>([]);
  let logsError = $state('');
  async function loadLogs() {
    const a = logsFor;
    if (!a) return;
    logsError = '';
    try {
      lines = await appLogs(a.catalog_id, 200);
    } catch (e) {
      logsError = errorMessage(e);
    }
  }
  const openLogs = (a: InstalledApp) => ((lines = []), (logsFor = a), loadLogs());

  const stateText = (s: string) => {
    const key = `admin.apps.install.states.${s}`;
    const v = t(key);
    return v === key ? s : v;
  };
  const columns = [
    { key: 'name', label: t('admin.apps.name'), sortable: true },
    { key: 'state', label: t('admin.apps.install.state'), sortable: true, value: (a: InstalledApp) => stateText(a.state) },
    { key: 'image', label: t('admin.apps.install.image') },
    { key: 'host_port', label: t('admin.apps.install.host_port') }
  ];
</script>

<section class="supervisor" aria-labelledby="sup-title">
  <h2 id="sup-title">{t('admin.apps.install.title')}</h2>
  {#if error}<p class="error" role="alert">{error}</p>{/if}

  {#if !loaded}
    <p class="meta">{t('common.loading')}</p>
  {:else if !info}
    <p class="meta">{t('admin.apps.install.unavailable')} {t('admin.apps.install.unavailable_docs')}</p>
  {:else}
    {#if !info.status.docker}
      <p class="error" role="alert">{t('admin.apps.install.docker_down', { reason: info.status.reason ?? '' })}</p>
    {/if}

    <h3>{t('admin.apps.install.catalog')}</h3>
    <ul class="cards">
      {#each catalog as c (c.id)}
        <li class="card">
          <strong>{c.name}</strong>
          <p class="meta">{$locale === 'en' ? c.description.en : c.description.de}</p>
          <p class="meta">{t('admin.apps.install.memory', { mb: c.memory_mb })}</p>
          {#if installedIds.has(c.id)}
            <span class="meta">{t('admin.apps.install.installed_badge')}</span>
          {:else}
            <button type="button" disabled={!info.status.docker || c.id in jobs} onclick={() => install(c.id)}>{t('admin.apps.install.install')}</button>
          {/if}
          {#if c.id in jobs}<p class="meta" role="status">{t('admin.apps.install.job_running', { step: jobs[c.id] })}</p>{/if}
        </li>
      {/each}
    </ul>

    <h3>{t('admin.apps.install.installed')}</h3>
    <DataTable {columns} rows={installed} rowKey={(a) => a.catalog_id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.apps.install.installed')} empty={t('admin.apps.install.none')}>
      {#snippet cell(a, col, text)}
        {text}
        {#if col.key === 'state'}
          {#if a.update_available}<strong class="update">{t('admin.apps.install.update_available')}</strong>{/if}
          {#if a.catalog_id in jobs}<span class="meta" role="status">{t('admin.apps.install.job_running', { step: jobs[a.catalog_id] })}</span>{/if}
        {/if}
      {/snippet}
      {#snippet actions(a)}
        {@const busy = a.catalog_id in jobs || !!a.updating}
        <button type="button" class="secondary" disabled={busy} onclick={() => run(a.catalog_id, 'start')}>{t('admin.apps.install.start')}</button>
        <button type="button" class="secondary" disabled={busy} onclick={() => run(a.catalog_id, 'stop')}>{t('admin.apps.install.stop')}</button>
        <button type="button" class="secondary" disabled={busy} onclick={() => run(a.catalog_id, 'restart')}>{t('admin.apps.install.restart')}</button>
        <button type="button" class={a.update_available ? '' : 'secondary'} disabled={busy} onclick={() => run(a.catalog_id, 'update')}>{t('admin.apps.install.update')}</button>
        <ActionMenu
          name={a.name}
          items={[
            { label: t('admin.apps.install.logs'), onclick: () => openLogs(a) },
            { label: t('admin.apps.install.remove'), danger: true, disabled: busy, onclick: () => askRemove(a) }
          ]}
        />
      {/snippet}
    </DataTable>
  {/if}
</section>

{#if removing}
  <Dialog title={t('admin.apps.install.remove_title', { name: removing.name })} oncancel={() => (removing = null)}>
    <form
      onsubmit={(e) => {
        e.preventDefault();
        confirmRemove();
      }}
    >
      <p>{t('admin.apps.install.remove_question', { name: removing.name })}</p>
      <label class="field inline"><input type="checkbox" bind:checked={deleteData} /> {t('admin.apps.install.delete_data')}</label>
      <p class="meta">{t('admin.apps.install.delete_data_hint')}</p>
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (removing = null)}>{t('common.cancel')}</button>
        <button type="submit" class="danger">{t('admin.apps.install.remove')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if logsFor}
  <Dialog title={t('admin.apps.install.logs_title', { name: logsFor.name })} oncancel={() => (logsFor = null)} wide closable>
    {#if logsError}<p class="error" role="alert">{logsError}</p>{/if}
    <pre class="logs" aria-label={t('admin.apps.install.logs')}>{lines.length ? lines.join('\n') : t('admin.apps.install.logs_empty')}</pre>
    <div class="actions">
      <button type="button" class="secondary" onclick={loadLogs}>{t('admin.apps.install.logs_reload')}</button>
      <button type="button" class="secondary" onclick={() => (logsFor = null)}>{t('admin.apps.install.close')}</button>
    </div>
  </Dialog>
{/if}

<style>
  .supervisor {
    margin-top: var(--space-6, 2rem);
  }
  .cards {
    list-style: none;
    margin: 0 0 1rem;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(14rem, 1fr));
    gap: 0.8rem;
  }
  .cards .card {
    display: grid;
    gap: 0.4rem;
    align-content: start;
  }
  .cards p {
    margin: 0;
  }
  .update {
    color: var(--color-warn);
    font-weight: 600;
  }
  .logs {
    max-height: 24rem;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-family: ui-monospace, monospace;
    font-size: var(--font-size-s);
    margin: 0 0 1rem;
  }
</style>
