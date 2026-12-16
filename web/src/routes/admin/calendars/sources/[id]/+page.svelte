<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import {
    calendarErrorMessage,
    deleteCalendarSource,
    discoverCalendars,
    errorClassText,
    isICloud,
    kindLabel,
    listCalendarPlugins,
    listCalendarSources,
    pluginPageHref,
    PLUGIN_ERROR_CLASSES,
    problemText,
    setSourceCalendars,
    syncCalendarSource,
    syncText,
    updateCalendarSource,
    type AdminCalendar,
    type CalendarSource,
    type RemoteCalendar,
    type SourcePatch
  } from '$lib/admin/calendars';
  import { ApiError } from '$lib/api';
  import { compareNames } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { onCalendarsChanged } from '$lib/ws';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /**
   * Verwaltung › Kalender › a source: its connection (the password is
   * only ever written: "gesetzt" or a new one), the interval, the state of
   * the last sync with "Jetzt abgleichen", and its calendars.
   */
  const id = $derived(page.params.id ?? '');
  let source = $state<CalendarSource | null>(null);
  let loaded = $state(false);
  let error = $state('');
  let form = $state({ name: '', url: '', username: '', password: '', removePassword: false, interval_min: 15 });
  let saved = $state(false);
  let editOpen = $state(false);
  const act = new Act(calendarErrorMessage);
  // A failing server is shown by the reloaded state (its stored error class), not twice.
  const syncAct = new Act((e) => (e instanceof ApiError && e.code === 'calendar_remote' ? '' : calendarErrorMessage(e)));
  const calAct = new Act(calendarErrorMessage);
  const confirm = new Confirmer();
  let synced = $state(false);
  /** The name of the plugin of a plugin source (best effort; the id until known). */
  let pluginName = $state('');
  const isPlugin = $derived(source?.kind === 'plugin');
  const pluginHref = $derived(source ? pluginPageHref(source) : null);

  /** The calendars the server offers now (after "Kalender neu laden"), with the chosen urls. */
  let offered = $state<null | { found: RemoteCalendar[]; selected: string[] }>(null);

  function adopt(s: CalendarSource) {
    source = s;
    // The password is never filled in: only a new one is typed.
    form = { name: s.name, url: s.url, username: s.username, password: '', removePassword: false, interval_min: s.interval_min };
  }

  async function loadPluginName(pluginId: string) {
    try {
      pluginName = (await listCalendarPlugins()).find((p) => p.id === pluginId)?.name ?? '';
    } catch {
      pluginName = '';
    }
  }

  async function load(sourceId: string, keepForm = false) {
    try {
      const s = (await listCalendarSources()).find((x) => x.id === sourceId);
      if (s) {
        if (keepForm) source = s;
        else adopt(s);
        error = '';
        if (s.kind === 'plugin') void loadPluginName(s.plugin_id);
      } else {
        source = null;
        error = t('admin.calendars.not_found');
      }
    } catch (e) {
      error = calendarErrorMessage(e);
    }
    loaded = true;
  }

  $effect(() => {
    void load(id);
  });

  // After creating a source the core syncs it by itself: reload when it
  // announces its calendars, and look again a little later in case it did not.
  onMount(() => {
    const off = onCalendarsChanged(() => void load(id, true));
    const timers = [1500, 5000].map((ms) =>
      setTimeout(() => {
        if (source && !source.last_sync_at && !source.last_error) void load(id, true);
      }, ms)
    );
    return () => {
      off();
      timers.forEach(clearTimeout);
    };
  });

  /** A new address or account without a new password: the core drops the stored password then. */
  const needsPassword = $derived(
    !!source && source.kind !== 'plugin' && source.has_secret && (form.url.trim() !== source.url || form.username !== source.username) && !form.password && !form.removePassword
  );

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
    const s = source;
    if (!s) return;
    const f = form;
    const patch: SourcePatch = {};
    if (f.name.trim() !== s.name) patch.name = f.name.trim();
    if (f.interval_min !== s.interval_min) patch.interval_min = f.interval_min;
    // A plugin source has no address, account or password: only name and interval.
    if (s.kind !== 'plugin') {
      if (f.url.trim() !== s.url) patch.url = f.url.trim();
      if (f.username !== s.username) patch.username = f.username;
      if (f.password) patch.password = f.password;
      else if (f.removePassword) patch.password = '';
    }
    const ok = await act.run(async () => adopt(await updateCalendarSource(id, patch)));
    if (ok) {
      saved = true;
      editOpen = false;
    }
  }

  function openEdit() {
    if (source) adopt(source);
    act.error = '';
    saved = false;
    editOpen = true;
  }

  async function syncNow() {
    synced = false;
    const ok = await syncAct.run(async () => {
      await syncCalendarSource(id);
    });
    synced = ok;
    // A failed sync stores its error class; show it, too.
    await load(id, true);
  }

  async function recheck() {
    const s = source;
    if (!s) return;
    await calAct.run(async () => {
      const res = await discoverCalendars({ kind: s.kind, sourceId: s.id });
      const known = new Set(s.calendars.map((c) => c.url));
      offered = { found: res.calendars, selected: res.calendars.filter((c) => known.has(c.url)).map((c) => c.url) };
    });
  }

  function toggle(url: string, on: boolean) {
    if (!offered) return;
    offered.selected = on ? [...offered.selected, url] : offered.selected.filter((u) => u !== url);
  }

  async function applyCalendars() {
    const o = offered;
    if (!o) return;
    const ok = await calAct.run(async () => {
      await setSourceCalendars(id, o.found.filter((c) => o.selected.includes(c.url)));
    });
    if (ok) {
      offered = null;
      await load(id, true);
    }
  }

  async function remove() {
    if (await act.run(() => deleteCalendarSource(id))) await goto('/admin/calendars');
  }

  const problems = (c: AdminCalendar) =>
    (c.problems ?? [])
      .map(problemText)
      .filter(Boolean)
      .join(', ');
  const calendarHref = (c: AdminCalendar) => `/admin/calendars/${encodeURIComponent(c.id)}`;
  const calendarColumns = [
    { key: 'name', label: t('admin.calendars.calendar_name'), sortable: true },
    { key: 'writable', label: t('admin.calendars.calendar_writable'), value: (c: AdminCalendar) => (c.writable ? t('admin.calendars.writable') : t('admin.calendars.read_only')) },
    { key: 'problems', label: t('admin.calendars.problems'), value: problems }
  ];
  const showProblems = $derived(!!source?.calendars.some((c) => problems(c)));
  const shownColumns = $derived(showProblems ? calendarColumns : calendarColumns.slice(0, 2));
</script>

<svelte:head><title>{source?.name ?? t('admin.calendars.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{source?.name ?? t('admin.calendars.title')}</h1>
  {#if source}<div class="actions"><button type="button" onclick={openEdit}>{t('admin.edit')}</button></div>{/if}
</div>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if source}
  <section class="card state" aria-label={t('admin.calendars.last_sync')}>
    <p><strong>{t('admin.calendars.kind')}:</strong> {kindLabel(source)}</p>
    <p data-testid="last-sync"><strong>{t('admin.calendars.last_sync')}:</strong> {syncText(source.last_sync_at)}</p>
    {#if source.last_error}
      <p class="error" role="alert" data-testid="source-error"><strong>{t('admin.calendars.error')}:</strong> {errorClassText(source.last_error)}</p>
      {#if pluginHref && PLUGIN_ERROR_CLASSES.includes(source.last_error)}
        <p><a href={pluginHref} data-testid="plugin-link">{t('admin.calendars.plugin_open')}</a></p>
      {/if}
    {/if}
    <div class="row">
      <button type="button" onclick={syncNow} disabled={syncAct.busy}>{syncAct.busy ? t('admin.calendars.syncing') : t('admin.calendars.sync_now')}</button>
      {#if synced}<span class="meta" role="status">{t('admin.calendars.synced')}</span>{/if}
    </div>
    {#if syncAct.error}<p class="error" role="alert">{syncAct.error}</p>{/if}
  </section>

  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <dl class="card summary">
    {#if isPlugin}
      <dt>{t('admin.calendars.plugin')}</dt>
      <dd>{#if pluginHref}<a href={pluginHref}>{pluginName || source.plugin_id}</a>{:else}{pluginName || source.plugin_id}{/if}</dd>
    {:else}
      <dt>{t('admin.calendars.url')}</dt><dd>{source.url}</dd>
      {#if source.username}<dt>{t('admin.calendars.username')}</dt><dd>{source.username}</dd>{/if}
      <dt>{t('admin.calendars.password')}</dt><dd>{source.has_secret ? t('admin.calendars.password_set') : t('admin.calendars.password_none')}</dd>
    {/if}
    <dt>{t('admin.calendars.interval')}</dt><dd>{source.interval_min}</dd>
  </dl>
  {#if editOpen}
    <Dialog title={t('admin.edit')} oncancel={() => (editOpen = false)}>
      <form class="settings" onsubmit={save} aria-label={t('admin.calendars.settings')}>
        <label class="field"><span>{t('admin.calendars.name')}</span><input bind:value={form.name} required autocomplete="off" /></label>
        {#if !isPlugin}
          <label class="field"><span>{t('admin.calendars.url')}</span><input type="url" bind:value={form.url} required autocomplete="off" /></label>
          <label class="field"><span>{t('admin.calendars.username')}</span><input bind:value={form.username} autocomplete="off" /></label>
          <label class="field">
            <span id="password-state">{t('admin.calendars.password')}: {source.has_secret ? t('admin.calendars.password_set') : t('admin.calendars.password_none')}</span>
            <!-- The label names the input; the stored state and the hint stay audible as its description. -->
            <input
              type="password"
              bind:value={form.password}
              placeholder={t('admin.calendars.password_new')}
              aria-label={t('admin.calendars.password_new')}
              aria-describedby="password-state password-hint"
              autocomplete="new-password"
            />
            <span class="meta" id="password-hint" data-testid="password-hint">{needsPassword ? t('admin.calendars.password_required') : t('admin.calendars.password_keep')}</span>
          </label>
          {#if source.has_secret}
            <label class="field inline"><input type="checkbox" bind:checked={form.removePassword} disabled={!!form.password} /> {t('admin.calendars.password_remove')}</label>
          {/if}
          {#if source.kind === 'caldav' && isICloud(form.url)}<p class="meta">{t('admin.calendars.icloud_hint')}</p>{/if}
        {/if}
        <label class="field">
          <span>{t('admin.calendars.interval')}</span>
          <input type="number" min="5" max="1440" step="1" bind:value={form.interval_min} required />
        </label>
        {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (editOpen = false)}>{t('common.cancel')}</button>
          <button type="submit" disabled={act.busy || needsPassword}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  {/if}

  <div class="head">
    <h2 class="title">{t('admin.calendars.calendars')}</h2>
    {#if source.kind === 'caldav'}
      <button type="button" class="secondary" onclick={recheck} disabled={calAct.busy}>{t('admin.calendars.recheck')}</button>
    {/if}
  </div>
  {#if calAct.error && !offered}<p class="error" role="alert">{calAct.error}</p>{/if}
  {#if offered}
    <Dialog title={t('admin.calendars.select_calendars')} oncancel={() => (offered = null)}>
    <fieldset class="choices">
      <legend>{t('admin.calendars.select_calendars')}</legend>
      <p class="meta">{t('admin.calendars.calendars_hint')}</p>
      {#each [...offered.found].sort((a, b) => compareNames(a.name, b.name)) as c (c.url)}
        <label>
          <input type="checkbox" checked={offered.selected.includes(c.url)} onchange={(e) => toggle(c.url, e.currentTarget.checked)} />
          {c.name || c.url}
        </label>
      {/each}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (offered = null)}>{t('common.cancel')}</button>
        <button type="button" onclick={applyCalendars} disabled={calAct.busy}>{t('admin.calendars.apply_calendars')}</button>
      </div>
    </fieldset>
    {#if calAct.error}<p class="error" role="alert">{calAct.error}</p>{/if}
    </Dialog>
  {/if}
  <DataTable
    columns={shownColumns}
    rows={source.calendars}
    rowKey={(c) => c.id}
    defaultSort={{ key: 'name', dir: 'asc' }}
    caption={t('admin.calendars.calendars')}
    rowHref={calendarHref}
    empty={t('admin.calendars.calendars_none')}
  >
    {#snippet cell(c, col, text)}
      {#if col.key === 'name'}<a href={calendarHref(c)}>{text}</a>{:else}{text}{/if}
    {/snippet}
  </DataTable>

  <div class="row danger-zone">
    <button type="button" class="danger" onclick={() => confirm.ask(t('admin.calendars.confirm_delete', { name: source!.name }), remove, t('admin.delete'))}>
      {t('admin.delete')}
    </button>
  </div>
{/if}

<ConfirmHost c={confirm} />

<style>
  .settings,
  .state {
    display: grid;
    gap: var(--space-3);
  }
  .state,
  .summary {
    margin: 0 0 var(--space-4);
  }
  .summary {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
  }
  .summary dt {
    color: var(--color-text-muted);
  }
  .summary dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    margin: var(--space-5) 0 var(--space-2);
  }
  .title {
    font-size: var(--font-size-l);
    margin: 0;
  }
  .danger-zone {
    margin-top: var(--space-5);
  }
</style>
