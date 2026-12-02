<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import ConfirmHost from './ConfirmHost.svelte';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';

  /**
   * Verwaltung › Sicherung › Cloud-Sicherung: a WebDAV directory (Nextcloud,
   * ownCloud, NAS), an S3 bucket or the app folder of a OneDrive account
   * every backup is uploaded to, encrypted with the installation's key (the
   * recovery key opens it). Edited in a dialog; OneDrive signs in there with
   * the device code flow (code and link are shown, the server polls).
   */
  interface Remote {
    kind: string;
    url: string;
    region: string;
    username: string;
    has_password: boolean;
    client_id: string;
    tenant: string;
    connected: boolean;
    enabled: boolean;
    last_ok_at: string | null;
    last_file: string;
    last_error: string;
  }

  let remote = $state<Remote | null>(null);
  let loaded = $state(false);
  let loadError = $state('');
  let testResult = $state<{ ok: boolean; error?: string } | null>(null);
  let form = $state<null | { kind: string; region: string; url: string; username: string; password: string; removePassword: boolean; enabled: boolean; clientId: string; tenant: string }>(null);
  interface Login {
    user_code: string;
    verification_uri: string;
    interval: number;
  }
  let login = $state<(Login & { status: 'pending' | 'done' | 'error'; error: string }) | null>(null);
  let pollTimer: ReturnType<typeof setTimeout> | undefined;
  let pollGen = 0;

  function stopPolling() {
    pollGen++;
    clearTimeout(pollTimer);
    login = null;
  }
  onDestroy(() => {
    pollGen++;
    clearTimeout(pollTimer);
  });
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
      enabled: remote?.enabled ?? true,
      clientId: remote?.client_id ?? '',
      tenant: remote?.tenant || 'consumers'
    };
  }

  function close() {
    stopPolling();
    form = null;
  }

  function oneDriveBody(f: NonNullable<typeof form>): Record<string, unknown> {
    return { kind: 'onedrive', client_id: f.clientId.trim(), tenant: f.tenant, enabled: f.enabled };
  }

  /** Saves the OneDrive settings, then starts the device login and polls its outcome. */
  async function signIn() {
    const f = form;
    if (!f) return;
    stopPolling();
    let started: Login | null = null;
    const ok = await act.run(async () => {
      remote = (await request<{ remote: Remote }>('PUT', '/admin/backup-remote', oneDriveBody(f))).remote;
      started = (await request<{ login: Login }>('POST', '/admin/backup-remote/onedrive/login')).login;
    });
    if (!ok || !started) return;
    const l: Login = started;
    login = { ...l, status: 'pending', error: '' };
    const gen = ++pollGen;
    const poll = async () => {
      let st: { status: string; error?: string } | null = null;
      try {
        st = await request<{ status: string; error?: string }>('GET', '/admin/backup-remote/onedrive/login');
      } catch {
        // a hiccup: try again
      }
      if (gen !== pollGen) return;
      if (st?.status === 'done') {
        await load();
        if (gen !== pollGen) return;
        login = { ...l, status: 'done', error: '' };
        testResult = null;
        return;
      }
      if (st && st.status !== 'pending') {
        login = { ...l, status: 'error', error: st.error ?? '' };
        return;
      }
      pollTimer = setTimeout(poll, Math.max(l.interval, 1) * 1000);
    };
    pollTimer = setTimeout(poll, Math.max(l.interval, 1) * 1000);
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const body: Record<string, unknown> =
      f.kind === 'onedrive' ? oneDriveBody(f) : { kind: f.kind, region: f.region.trim(), url: f.url.trim(), username: f.username.trim(), enabled: f.enabled };
    if (f.kind !== 'onedrive') {
      if (f.password) body.password = f.password;
      else if (f.removePassword) body.password = '';
    }
    let next: Remote | null = null;
    if (await act.run(async () => (next = (await request<{ remote: Remote }>('PUT', '/admin/backup-remote', body)).remote))) {
      remote = next;
      stopPolling();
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
      {#if remote.kind === 'onedrive'}
        <dt>{t('admin.backup.remote.client_id')}</dt><dd>{remote.client_id}</dd>
        <dt>{t('admin.backup.remote.account')}</dt><dd>{remote.connected ? t('admin.backup.remote.signed_in') : t('admin.backup.remote.signed_out')}</dd>
      {:else}
        <dt>{t('admin.backup.remote.url')}</dt><dd>{remote.url}</dd>
      {/if}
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
  <Dialog title={t('admin.backup.remote.title')} oncancel={close}>
    <form class="remote-form" onsubmit={save}>
      <label class="field">
        <span>{t('admin.backup.remote.kind')}</span>
        <select bind:value={form.kind}>
          <option value="webdav">{t('admin.backup.remote.kinds.webdav')}</option>
          <option value="s3">{t('admin.backup.remote.kinds.s3')}</option>
          <option value="onedrive">{t('admin.backup.remote.kinds.onedrive')}</option>
        </select>
      </label>
      {#if form.kind === 'onedrive'}
        <p class="meta">{t('admin.backup.remote.onedrive_hint')}</p>
        <label class="field">
          <span>{t('admin.backup.remote.client_id')}</span>
          <input bind:value={form.clientId} required placeholder="00000000-0000-0000-0000-000000000000" autocomplete="off" spellcheck="false" />
        </label>
        <label class="field">
          <span>{t('admin.backup.remote.tenant')}</span>
          <select bind:value={form.tenant}>
            <option value="consumers">{t('admin.backup.remote.tenants.consumers')}</option>
            <option value="common">{t('admin.backup.remote.tenants.common')}</option>
          </select>
        </label>
        {#if login}
          <div class="device" role="status">
            {#if login.status === 'done'}
              <p>{t('admin.backup.remote.login_done')}</p>
            {:else if login.status === 'error'}
              <p class="error">{t('admin.backup.remote.login_failed', { error: login.error })}</p>
            {:else}
              <p>{t('admin.backup.remote.login_steps')}</p>
              <p><a href={login.verification_uri} target="_blank" rel="noopener noreferrer">{login.verification_uri}</a></p>
              <p class="code" aria-label={t('admin.backup.remote.login_code')}>{login.user_code}</p>
              <p class="meta">{t('admin.backup.remote.login_waiting')}</p>
            {/if}
          </div>
        {:else if remote?.connected && remote.client_id.toLowerCase() === form.clientId.trim().toLowerCase() && remote.tenant === form.tenant}
          <p class="meta">{t('admin.backup.remote.signed_in')}</p>
        {/if}
        <div class="actions">
          <button type="button" class="secondary" disabled={act.busy || !form.clientId.trim()} onclick={signIn}>{t('admin.backup.remote.login')}</button>
        </div>
      {/if}
      {#if form.kind !== 'onedrive'}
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
      {/if}
      <label class="field inline"><input type="checkbox" bind:checked={form.enabled} /> {t('admin.backup.remote.enabled')}</label>
      <p class="meta">{t('admin.backup.remote.encrypted_hint')}</p>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={close}>{t('common.cancel')}</button>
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
  .device {
    padding: var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md, 8px);
  }
  .device p {
    margin: var(--space-1) 0;
  }
  .device .code {
    font-size: 1.6rem;
    font-weight: 600;
    letter-spacing: 0.15em;
    font-family: var(--font-mono, monospace);
    user-select: all;
  }
  .remote-form {
    display: grid;
    gap: var(--space-3);
  }
</style>
