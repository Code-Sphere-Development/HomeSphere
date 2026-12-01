<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { API_BASE, ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';
  import { hasUpdate, systemUpdateAvailable } from '$lib/systemUpdate';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  interface Commit {
    repo: string;
    sha: string;
    date: string;
    subject: string;
  }
  interface UpdateStatus {
    version: string;
    agent: boolean;
    state: string;
    step: string;
    started_at: string | null;
    finished_at: string | null;
    checked_at: string | null;
    message: string;
    available: boolean;
    commits: Commit[];
    // What the web interface asked for (marker), and what the host used at its last check.
    channel_setting?: Channel;
    channel?: Channel | '';
    channel_pinned?: boolean;
    current_version?: string;
    target?: string;
    latest_release?: { tag: string; date: string } | null;
    release_url?: string;
    // A note of the host service to look at (a moved release tag, a release it will not install).
    needs_attention?: string;
    blocked_release?: string;
  }
  type Channel = 'stable' | 'beta';

  const POLL_MS = 5000;
  // How long a request may wait for the host service before the page gives up waiting.
  const PICKUP_MS = 300_000;
  const TERMINAL = ['done', 'failed', 'rolled_back'];

  let status = $state<UpdateStatus | null>(null);
  let loadError = $state('');
  let notice = $state('');
  // The request was not picked up by the host service within PICKUP_MS.
  let notPickedUp = $state(false);
  // '' = idle; 'requested' = asked, the host has not started yet; 'running' = the update is running
  // (the core may be down: then only the ping answers).
  let phase = $state<'' | 'requested' | 'running'>('');
  let channelDialog = $state(false);
  let channelChoice = $state<Channel>('stable');
  const channelAct = new Act((e) => (e instanceof ApiError && e.code === 'channel_pinned' ? t('admin.update.err_channel_pinned') : errorMessage(e)));
  const act = new Act((e) => (e instanceof ApiError && (e.code === 'no_agent' || e.code === 'busy') ? t(e.code === 'no_agent' ? 'admin.update.err_no_agent' : 'admin.update.err_busy') : errorMessage(e)));
  const confirm = new Confirmer();

  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => {
    stopped = true;
    clearTimeout(timer);
  });

  async function load() {
    try {
      status = await request<UpdateStatus>('GET', '/admin/system/update');
      systemUpdateAvailable.set(hasUpdate(status) ? 1 : 0);
      loadError = '';
      return true;
    } catch (e) {
      loadError = errorMessage(e);
      return false;
    }
  }

  onMount(async () => {
    await load();
    if (status?.state === 'running') follow('running');
  });

  async function ping(): Promise<boolean> {
    try {
      return (await fetch(`${API_BASE}/ping`, { cache: 'no-store' })).ok;
    } catch {
      return false;
    }
  }

  // follow watches an update: every few seconds it pings the core. Once the core answered again after
  // it was down, the page reloads (the result of the update is then shown from status.json). While
  // the core stays up (the update stopped early) the status tells when it is over.
  function follow(start: 'requested' | 'running') {
    phase = start;
    notice = '';
    notPickedUp = false;
    const began = Date.now();
    // A result with another end time than before is the one of this update.
    const before = status?.finished_at ?? null;
    let seenDown = false;
    const tick = async () => {
      if (stopped) return;
      const up = await ping();
      if (stopped) return;
      if (!up) seenDown = true;
      else if (seenDown) {
        location.reload();
        return;
      } else if (await load()) {
        if (status?.state === 'running') phase = 'running';
        else if (TERMINAL.includes(status?.state ?? '') && (phase === 'running' || status?.finished_at !== before)) {
          phase = '';
          return;
        } else if (phase === 'requested' && Date.now() - began > PICKUP_MS) {
          phase = '';
          notPickedUp = true;
          return;
        }
      }
      timer = setTimeout(tick, POLL_MS);
    };
    timer = setTimeout(tick, POLL_MS);
  }

  async function check() {
    notice = '';
    if (await act.run(() => request('POST', '/admin/system/update/check'))) {
      notice = t('admin.update.check_requested');
      // The host answers within seconds; a few reloads show the result.
      for (const ms of [3000, 8000, 20000]) {
        timer = setTimeout(() => !stopped && load(), ms);
      }
    }
  }

  // The channel in force: the host's if it pins one, else what the interface asked for.
  const channelNow = $derived<Channel>(status?.channel_pinned && status.channel ? status.channel : (status?.channel_setting ?? 'stable'));
  // Asked for, but the host has not checked with it yet.
  const channelPending = $derived(!!status && !status.channel_pinned && !!status.channel && status.channel !== channelNow);

  function openChannel() {
    channelChoice = channelNow;
    channelAct.error = '';
    channelDialog = true;
  }

  async function saveChannel(e: Event) {
    e.preventDefault();
    if (await channelAct.run(() => request('PUT', '/admin/system/update/channel', { channel: channelChoice }))) {
      channelDialog = false;
      await load();
      // The host checks with the new channel within seconds; a few reloads show the result.
      for (const ms of [3000, 8000, 20000]) {
        timer = setTimeout(() => !stopped && load(), ms);
      }
    }
  }

  async function update() {
    if (await act.run(() => request('POST', '/admin/system/update'))) follow('requested');
  }

  const when = (s: string | null) => (s ? formatDate(new Date(s)) : t('admin.update.never'));
  const columns = [
    { key: 'date', label: t('admin.update.date'), sortable: true, sortValue: (c: Commit) => c.date },
    { key: 'repo', label: t('admin.update.repo'), sortable: true },
    { key: 'subject', label: t('admin.update.subject'), sortable: true }
  ];
</script>

<svelte:head><title>{t('admin.update.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.update.title')}</h1>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

{#if phase}
  <section class="card" role="status" aria-labelledby="u-running">
    <h2 id="u-running">{t('admin.update.running_title')}</h2>
    <p>{t('admin.update.running_hint')}</p>
    <p class="meta">
      {#if phase === 'running' && status?.step}{t('admin.update.step', { step: label('admin.update.steps', status.step) })}{:else}{t('admin.update.waiting')}{/if}
    </p>
  </section>
{:else if status}
  {#if !status.agent}
    <p class="warnbox" role="note">{t('admin.update.no_agent')}</p>
  {/if}
  {#if status.needs_attention}
    <p class="warnbox" role="alert"><strong>{t('admin.update.needs_attention')}:</strong> {status.needs_attention}</p>
  {/if}
  {#if notPickedUp}
    <p class="warnbox" role="alert">{t('admin.update.not_picked_up')}</p>
  {/if}

  <section class="card block" aria-labelledby="u-state">
    <h2 id="u-state">{t('admin.update.title')}</h2>
    <dl class="facts">
      <dt>{t('admin.update.current')}</dt>
      <dd>{status.version}</dd>
      <dt>{t('admin.update.channel')}</dt>
      <dd>
        {label('admin.update.channels', channelNow)}
        <button type="button" class="secondary small" disabled={!!status.channel_pinned} onclick={openChannel}>{t('admin.update.channel_change')}</button>
      </dd>
      <dt>{t('admin.update.latest_release')}</dt>
      <dd>
        {#if status.latest_release}
          {#if status.release_url}
            <a href={status.release_url} target="_blank" rel="noopener noreferrer">{status.latest_release.tag}</a>
          {:else}
            {status.latest_release.tag}
          {/if}
          {#if status.latest_release.date}({formatDate(new Date(status.latest_release.date))}){/if}
          {#if status.release_url}<span class="meta">· {t('admin.update.release_notes')}</span>{/if}
        {:else}
          {t('admin.update.no_release')}
        {/if}
      </dd>
      {#if status.blocked_release}
        <dt>{t('admin.update.blocked_release')}</dt>
        <dd>{status.blocked_release}</dd>
      {/if}
      {#if status.available && status.target}
        <dt>{t('admin.update.target')}</dt>
        <dd>{status.target}</dd>
      {/if}
      <dt>{t('admin.update.checked')}</dt>
      <dd>{when(status.checked_at)}</dd>
      <dt>{t('admin.update.last')}</dt>
      <dd>{label('admin.update.states', status.state || 'idle')}</dd>
      {#if status.finished_at}
        <dt>{t('admin.update.finished')}</dt>
        <dd>{when(status.finished_at)}</dd>
      {/if}
      {#if status.message}
        <dt>{t('admin.update.message')}</dt>
        <dd>{status.message}</dd>
      {/if}
    </dl>
    {#if status.channel_pinned}<p class="meta" role="note">{t('admin.update.channel_pinned')}</p>{/if}
    {#if channelPending}<p class="meta" role="status">{t('admin.update.channel_pending', { channel: label('admin.update.channels', channelNow) })}</p>{/if}
    {#if status.agent}
      <p>{status.available ? t('admin.update.available') : t('admin.update.up_to_date')}</p>
    {/if}
    {#if notice}<p class="meta" role="status">{notice}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" disabled={!status.agent || act.busy} onclick={check}>{t('admin.update.check')}</button>
      <button type="button" disabled={!status.agent || act.busy} onclick={() => confirm.ask(t('admin.update.confirm'), update, t('admin.update.update'))}>{t('admin.update.update')}</button>
    </div>
  </section>

  {#if status.commits.length > 0}
    <section aria-labelledby="u-commits">
      <h2 id="u-commits">{t('admin.update.commits')}</h2>
      <DataTable {columns} rows={status.commits} rowKey={(c) => `${c.repo}/${c.sha}`} defaultSort={{ key: 'date', dir: 'desc' }} caption={t('admin.update.commits')} />
    </section>
  {/if}
{:else if !loadError}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if channelDialog}
  <Dialog title={t('admin.update.channel_title')} oncancel={() => (channelDialog = false)}>
    <form onsubmit={saveChannel}>
      <fieldset class="choices">
        <legend>{t('admin.update.channel')}</legend>
        {#each ['stable', 'beta'] as c (c)}
          <label class="choice">
            <input type="radio" name="update-channel" bind:group={channelChoice} value={c} />
            <span><strong>{label('admin.update.channels', c)}</strong><br /><span class="meta">{t(`admin.update.channel_${c}_desc`)}</span></span>
          </label>
        {/each}
      </fieldset>
      <p class="meta">{t('admin.update.channel_note')}</p>
      {#if channelAct.error}<p class="error" role="alert">{channelAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (channelDialog = false)}>{t('common.cancel')}</button>
        <button type="submit" disabled={channelAct.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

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
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.3rem 1rem;
    margin: 0 0 0.8rem;
  }
  .facts dd {
    margin: 0;
  }
  .choice {
    display: flex;
    gap: 0.6rem;
    align-items: flex-start;
    margin: 0.5rem 0;
  }
  .small {
    margin-left: 0.6rem;
    padding: 0.1rem 0.6rem;
  }
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
  }
</style>
