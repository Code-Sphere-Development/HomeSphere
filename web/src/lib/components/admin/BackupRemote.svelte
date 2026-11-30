<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import ConfirmHost from './ConfirmHost.svelte';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';

  /**
   * Verwaltung › Sicherung › Cloud-Sicherung: a WebDAV directory (Nextcloud,
   * ownCloud, NAS) every backup is uploaded to, encrypted with the
   * installation's key (the recovery key opens it). Edited in a dialog.
   */
  interface Remote {
    kind: string;
    url: string;
    region: string;
    username: string;
    has_password: boolean;
    enabled: boolean;
    last_ok_at: string | null;
    last_file: string;
    last_error: string;
  }

  let remote = $state<Remote | null>(null);
  let loaded = $state(false);
  let loadError = $state('');
  let testResult = $state<{ ok: boolean; error?: string } | null>(null);
  let form = $state<null | { kind: string; region: string; url: string; username: string; password: string; removePassword: boolean; enabled: boolean }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      remote = (await request<{ remote: Remote | null }>('GET', '/admin/backup-remote')).remote;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  function open() {
    act.error = '';
    form = {
      kind: remote?.kind ?? 'webdav',
      region: remote?.region ?? '',
      url: remote?.url ?? '',
      username: remote?.username ?? '',
      password: '',
      removePassword: false,
      enabled: remote?.enabled ?? true
    };
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const body: Record<string, unknown> = { kind: f.kind, region: f.region.trim(), url: f.url.trim(), username: f.username.trim(), enabled: f.enabled };
    if (f.password) body.password = f.password;
    else if (f.removePassword) body.password = '';
    let next: Remote | null = null;
    if (await act.run(async () => (next = (await request<{ remote: Remote }>('PUT', '/admin/backup-remote', body)).remote))) {
      remote = next;
      form = null;
      testResult = null;
    }
  }

  async function test() {
    testResult = null;
    let res: { ok: boolean; error?: string } | null = null;
    if (await act.run(async () => (res = await request<{ ok: boolean; error?: string }>('POST', '/admin/backup-remote/test')))) testResult = res;
  }

  async function remove() {
    if (await act.run(() => request('DELETE', '/admin/backup-remote'))) {
      remote = null;
      testResult = null;
    }
  }
</script>

<section class="card block" aria-labelledby="b-remote">
  <div class="head">
    <h2 id="b-remote">{t('admin.backup.remote.title')}</h2>
    <button type="button" onclick={open}>{remote ? t('admin.edit') : t('admin.backup.remote.setup')}</button>
  </div>
  <p class="meta">{t('admin.backup.remote.hint')}</p>
  {#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
  {#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
  {#if !loaded}
    <p class="meta">{t('common.loading')}</p>
  {:else if remote}
    <dl class="summary">
      <dt>{t('admin.backup.remote.kind')}</dt><dd>{t(`admin.backup.remote.kinds.${remote.kind}`)}{remote.region ? ` · ${remote.region}` : ''}</dd>
      <dt>{t('admin.backup.remote.url')}</dt><dd>{remote.url}</dd>
      {#if remote.username}<dt>{t('admin.backup.remote.username')}</dt><dd>{remote.username}</dd>{/if}
      <dt>{t('admin.backup.remote.status')}</dt>
      <dd>
        {#if !remote.enabled}{t('admin.backup.remote.paused')}
        {:else if remote.last_error}<span class="error">{t('admin.backup.remote.failed', { error: remote.last_error })}</span>
        {:else if remote.last_ok_at}{t('admin.backup.remote.ok', { time: formatDate(new Date(remote.last_ok_at)), file: remote.last_file })}
        {:else}{t('admin.backup.remote.waiting')}{/if}
      </dd>
    </dl>
    {#if testResult}
      <p role="status" class:error={!testResult.ok}>{testResult.ok ? t('admin.backup.remote.test_ok') : t('admin.backup.remote.test_failed', { error: testResult.error ?? '' })}</p>
    {/if}
    <div class="actions">
      <button type="button" class="secondary" disabled={act.busy} onclick={test}>{t('admin.backup.remote.test')}</button>
      <button type="button" class="danger" disabled={act.busy} onclick={() => confirm.ask(t('admin.backup.remote.confirm_delete'), remove, t('admin.delete'))}>{t('admin.delete')}</button>
    </div>
  {:else}
    <p class="meta">{t('admin.backup.remote.none')}</p>
  {/if}
</section>

{#if form}
  <Dialog title={t('admin.backup.remote.title')} oncancel={() => (form = null)}>
    <form class="remote-form" onsubmit={save}>
      <label class="field">
        <span>{t('admin.backup.remote.kind')}</span>
        <select bind:value={form.kind}>
          <option value="webdav">{t('admin.backup.remote.kinds.webdav')}</option>
          <option value="s3">{t('admin.backup.remote.kinds.s3')}</option>
        </select>
      </label>
      <label class="field">
        <span>{form.kind === 's3' ? t('admin.backup.remote.s3_url') : t('admin.backup.remote.url')}</span>
        <input
          type="url"
          bind:value={form.url}
          required
          placeholder={form.kind === 's3' ? 'https://s3.eu-central-1.amazonaws.com/mein-bucket/homesphere/' : 'https://cloud.example.org/remote.php/dav/files/anna/Sicherungen/'}
          autocomplete="off"
          spellcheck="false"
        />
      </label>
      {#if form.kind === 's3'}
        <label class="field"><span>{t('admin.backup.remote.region')}</span><input bind:value={form.region} placeholder="eu-central-1" autocomplete="off" /></label>
      {/if}
      <label class="field"><span>{form.kind === 's3' ? t('admin.backup.remote.access_key') : t('admin.backup.remote.username')}</span><input bind:value={form.username} autocomplete="off" /></label>
      <label class="field">
        <span>{form.kind === 's3' ? t('admin.backup.remote.secret_key') : t('admin.backup.remote.password')}{remote?.has_password ? ` (${t('admin.backup.remote.password_set')})` : ''}</span>
        <input type="password" bind:value={form.password} autocomplete="new-password" placeholder={remote?.has_password ? t('admin.backup.remote.password_keep') : ''} />
      </label>
      {#if remote?.has_password}
        <p class="meta">{t('admin.backup.remote.password_rebind')}</p>
        <label class="field inline"><input type="checkbox" bind:checked={form.removePassword} disabled={!!form.password} /> {t('admin.backup.remote.password_remove')}</label>
      {/if}
      <label class="field inline"><input type="checkbox" bind:checked={form.enabled} /> {t('admin.backup.remote.enabled')}</label>
      <p class="meta">{t('admin.backup.remote.encrypted_hint')}</p>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .block {
    margin: 1.2rem 0;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
  }
  .head h2 {
    margin: 0;
    font-size: 1.15rem;
  }
  .summary {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
    margin: var(--space-2) 0;
  }
  .summary dt {
    color: var(--color-text-muted);
  }
  .summary dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .remote-form {
    display: grid;
    gap: var(--space-3);
  }
</style>
