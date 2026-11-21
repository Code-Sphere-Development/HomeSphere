<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { API_BASE, request, requestRaw } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatBytes, label } from '$lib/admin/format';
  import { waitForRestart } from '$lib/admin/restart';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import OneTimeSecret from '$lib/components/admin/OneTimeSecret.svelte';

  interface Info {
    name: string;
    kind: string;
    size: number;
    created_at: string;
  }
  interface Change {
    kind: string;
    id: string;
    action: string;
    reason?: string;
  }
  interface ImportResult {
    dry_run: boolean;
    changes: Change[];
    summary: Record<string, number>;
  }

  const MAX_UPLOAD = 1 << 30; // 1 GiB, as the core allows

  let backups = $state<Info[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  // Restart after a restore.
  let restarting = $state<'' | 'waiting' | 'manual' | 'failed'>('');
  let stopped = false;
  onDestroy(() => (stopped = true));

  // Recovery key (shown once).
  let password = $state('');
  let recoveryKey = $state<string | null>(null);
  onDestroy(() => (recoveryKey = null));

  // Upload and import files.
  let uploadFile = $state<File | null>(null);
  let uploadError = $state('');
  let importFile = $state<File | null>(null);
  let importResult = $state<ImportResult | null>(null);
  let applied = $state(false);

  async function load() {
    try {
      backups = (await request<{ backups: Info[] }>('GET', '/admin/backups')).backups;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const columns = [
    { key: 'created', label: t('admin.backup.created'), sortable: true, value: (b: Info) => formatDate(new Date(b.created_at)), sortValue: (b: Info) => Date.parse(b.created_at) },
    { key: 'name', label: t('admin.backup.name'), sortable: true },
    { key: 'kind', label: t('admin.backup.kind'), sortable: true, value: (b: Info) => label('admin.backup.kinds', b.kind) },
    { key: 'size', label: t('admin.backup.size'), sortable: true, value: (b: Info) => formatBytes(b.size), sortValue: (b: Info) => b.size }
  ];
  const changeCols = [
    { key: 'kind', label: t('admin.backup.change_kind'), sortable: true, value: (c: Change) => label('admin.backup.change_kinds', c.kind), sortValue: (c: Change) => [c.kind, c.id] },
    { key: 'id', label: t('admin.backup.change_id'), sortable: true },
    { key: 'action', label: t('admin.backup.change_action'), sortable: true, value: (c: Change) => label('admin.backup.actions', c.action) },
    { key: 'reason', label: t('admin.backup.change_reason'), value: (c: Change) => reasonText(c) }
  ];
  const reasonText = (c: Change) => (c.reason ? label('admin.backup.reasons', c.reason) : '');
  const skipped = $derived((importResult?.changes ?? []).filter((c) => c.action === 'skipped'));

  async function create() {
    if (await act.run(() => request('POST', '/admin/backups'))) await load();
  }
  async function remove(b: Info) {
    if (await act.run(() => request('DELETE', `/admin/backups/${encodeURIComponent(b.name)}`))) await load();
  }

  async function afterStaged(res: { restarting: boolean }) {
    if (!res.restarting) {
      restarting = 'manual';
      return;
    }
    restarting = 'waiting';
    const up = await waitForRestart({
      probe: async () => {
        try {
          await request('GET', '/auth/state');
          return true;
        } catch {
          return false;
        }
      },
      sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
      now: () => Date.now()
    });
    if (stopped) return;
    if (up) location.reload();
    else restarting = 'failed';
  }

  async function restore(b: Info) {
    let res: { restarting: boolean } | undefined;
    if (await act.run(async () => (res = await request<{ restarting: boolean }>('POST', `/admin/backups/${encodeURIComponent(b.name)}/restore`)))) {
      await afterStaged(res!);
    }
  }

  function pickUpload(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    uploadError = '';
    uploadFile = null;
    if (!f) return;
    if (f.size > MAX_UPLOAD) {
      uploadError = t('admin.backup.too_large');
      (e.currentTarget as HTMLInputElement).value = '';
      return;
    }
    uploadFile = f;
  }
  async function upload() {
    const f = uploadFile;
    if (!f) return;
    let res: { restarting: boolean } | undefined;
    if (await act.run(async () => (res = await requestRaw<{ restarting: boolean }>('POST', '/admin/backups/upload', f, 'application/vnd.sqlite3')))) {
      await afterStaged(res!);
    }
  }

  async function showKey(e: Event) {
    e.preventDefault();
    const pw = password;
    password = ''; // never kept in the page, whether the request succeeds or not
    let key = '';
    if (await act.run(async () => (key = (await request<{ key: string }>('POST', '/admin/recovery-key', { password: pw })).key))) {
      recoveryKey = key;
    }
  }

  function pickImport(e: Event) {
    importFile = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    importResult = null;
    applied = false;
  }
  async function runImport(dry: boolean) {
    const f = importFile;
    if (!f) return;
    let res: ImportResult | undefined;
    if (await act.run(async () => (res = await requestRaw<ImportResult>('POST', `/admin/import?dry_run=${dry}`, f, 'application/zip')))) {
      importResult = res!;
      applied = !dry;
    }
  }
</script>

<svelte:head><title>{t('admin.backup.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.backup.title')}</h1>

{#if restarting}
  <section class="card" role="status">
    {#if restarting === 'waiting'}<p>{t('admin.backup.restarting')}</p>
    {:else if restarting === 'manual'}<p>{t('admin.backup.restart_manual')}</p>
    {:else}<p class="error">{t('admin.backup.restart_failed')}</p>{/if}
  </section>
{:else}
  {#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
  {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

  <section aria-labelledby="b-list">
    <h2 id="b-list">{t('admin.backup.list')}</h2>
    <div class="actions"><button type="button" disabled={act.busy} onclick={create}>{t('admin.backup.create')}</button></div>
    {#if loaded}
      <DataTable {columns} rows={backups} rowKey={(b) => b.name} defaultSort={{ key: 'created', dir: 'desc' }} caption={t('admin.backup.list')}>
        {#snippet actions(b)}
          <a href={`${API_BASE}/admin/backups/${encodeURIComponent(b.name)}/download`} download={b.name}>{t('admin.backup.download')}</a>
          <button type="button" class="secondary" onclick={() => confirm.ask(t('admin.backup.confirm_restore', { name: b.name }), () => restore(b), t('admin.backup.restore'))}>{t('admin.backup.restore')}</button>
          <button type="button" class="danger" onclick={() => confirm.ask(t('admin.backup.confirm_delete', { name: b.name }), () => remove(b), t('admin.delete'))}>{t('admin.delete')}</button>
        {/snippet}
      </DataTable>
    {:else}
      <p class="meta">{t('common.loading')}</p>
    {/if}
  </section>

  <section class="card block" aria-labelledby="b-upload">
    <h2 id="b-upload">{t('admin.backup.upload')}</h2>
    <p class="meta">{t('admin.backup.upload_hint')}</p>
    <label class="field"><span>{t('admin.backup.file')}</span><input type="file" accept=".db,application/vnd.sqlite3,application/octet-stream" onchange={pickUpload} /></label>
    {#if uploadError}<p class="error" role="alert">{uploadError}</p>{/if}
    <div class="actions">
      <button type="button" class="danger" disabled={!uploadFile || act.busy} onclick={() => confirm.ask(t('admin.backup.confirm_upload', { name: uploadFile?.name ?? '' }), upload, t('admin.backup.restore'))}>{t('admin.backup.restore')}</button>
    </div>
  </section>

  <section class="card block" aria-labelledby="b-key">
    <h2 id="b-key">{t('admin.backup.recovery_key')}</h2>
    <p class="meta">{t('admin.backup.recovery_hint')}</p>
    <form onsubmit={showKey}>
      <label class="field"><span>{t('admin.backup.your_password')}</span><input type="password" bind:value={password} autocomplete="current-password" required /></label>
      <div class="actions"><button type="submit" disabled={act.busy}>{t('admin.backup.show_key')}</button></div>
    </form>
  </section>

  <section class="card block" aria-labelledby="b-export">
    <h2 id="b-export">{t('admin.backup.export_import')}</h2>
    <p class="meta">{t('admin.backup.export_hint')}</p>
    <div class="actions"><a class="btn" href={`${API_BASE}/admin/export`} download>{t('admin.backup.export')}</a></div>
    <label class="field"><span>{t('admin.backup.import_file')}</span><input type="file" accept=".zip,application/zip" onchange={pickImport} /></label>
    <div class="actions"><button type="button" class="secondary" disabled={!importFile || act.busy} onclick={() => runImport(true)}>{t('admin.backup.dry_run')}</button></div>

    {#if importResult}
      <h3>{applied ? t('admin.backup.import_applied') : t('admin.backup.dry_run_result')}</h3>
      <p>
        {t('admin.backup.summary', {
          create: importResult.summary.create ?? 0,
          update: importResult.summary.update ?? 0,
          unchanged: importResult.summary.unchanged ?? 0,
          skipped: importResult.summary.skipped ?? 0
        })}
      </p>
      {#if skipped.length > 0}
        <div class="warnbox" role="note">
          <strong>{t('admin.backup.skipped_title')}</strong>
          <ul>{#each skipped as c (`${c.kind}/${c.id}`)}<li>{label('admin.backup.change_kinds', c.kind)} {c.id}{c.reason ? `: ${reasonText(c)}` : ''}</li>{/each}</ul>
        </div>
      {/if}
      <DataTable columns={changeCols} rows={importResult.changes} rowKey={(c) => `${c.kind}/${c.id}`} defaultSort={{ key: 'kind', dir: 'asc' }} caption={t('admin.backup.dry_run_result')} />
      {#if !applied}
        <div class="actions">
          <button type="button" class="danger" disabled={act.busy} onclick={() => confirm.ask(t('admin.backup.confirm_import'), () => runImport(false), t('admin.backup.apply'))}>{t('admin.backup.apply')}</button>
        </div>
      {/if}
    {/if}
  </section>
{/if}

{#if recoveryKey !== null}
  <OneTimeSecret title={t('admin.backup.key_title')} hint={t('admin.backup.key_warning')} secret={recoveryKey} onclose={() => (recoveryKey = null)} />
{/if}

<ConfirmHost c={confirm} />

<style>
  h2 {
    font-size: 1.15rem;
    margin: 1.2rem 0 0.5rem;
  }
  h3 {
    font-size: 1rem;
  }
  .block {
    margin: 1.2rem 0;
    max-width: 40rem;
  }
  .block h2 {
    margin-top: 0;
  }
  .btn {
    padding: 0.6rem 1rem;
    border-radius: 0.6rem;
    background: var(--color-accent);
    color: var(--color-accent-text);
    text-decoration: none;
  }
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
  }
</style>
