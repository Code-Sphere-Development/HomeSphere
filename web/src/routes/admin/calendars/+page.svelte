<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import {
    createCalendarSource,
    deleteCalendarSource,
    discoverCalendars,
    ICLOUD_URL,
    kindLabel,
    calendarErrorMessage,
    listCalendarPlugins,
    listCalendarSources,
    statusText,
    syncText,
    type CalendarPlugin,
    type CalendarSource,
    type RemoteCalendar,
    type SourceChoice
  } from '$lib/admin/calendars';
  import { compareNames } from '$lib/floors';
  import { t } from '$lib/i18n';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /**
   * Verwaltung › Kalender: the sources (CalDAV, iCloud, ICS subscription)
   * with their calendars and state. A source's page sets it up; the events
   * themselves are kept on the Kalender dashboard.
   */
  let sources = $state<CalendarSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act(calendarErrorMessage);
  const confirm = new Confirmer();

  /** The add flow: kind → address and credentials → "Verbindung prüfen" → calendars → save. */
  interface Form {
    choice: SourceChoice;
    name: string;
    url: string;
    username: string;
    password: string;
    /** Only for the choice plugin: the plugins offered and the chosen one. */
    plugins: CalendarPlugin[];
    pluginId: string;
    /** The result of "Verbindung prüfen"; null until checked (and again after an input changed). */
    found: RemoteCalendar[] | null;
    events: number;
    selected: string[];
  }
  let form = $state<Form | null>(null);
  const checkAct = new Act(calendarErrorMessage);

  async function load() {
    try {
      sources = await listCalendarSources();
      loadError = '';
    } catch (e) {
      loadError = calendarErrorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const columns = [
    { key: 'name', label: t('admin.calendars.columns.name'), sortable: true },
    { key: 'kind', label: t('admin.calendars.columns.kind'), sortable: true, value: (s: CalendarSource) => kindLabel(s) },
    { key: 'calendars', label: t('admin.calendars.columns.calendars'), sortable: true, value: (s: CalendarSource) => s.calendars.length },
    {
      key: 'sync',
      label: t('admin.calendars.columns.last_sync'),
      sortable: true,
      value: (s: CalendarSource) => syncText(s.last_sync_at),
      // never synced first, then by time
      sortValue: (s: CalendarSource) => s.last_sync_at ?? ''
    },
    { key: 'status', label: t('admin.calendars.columns.status'), value: (s: CalendarSource) => statusText(s) }
  ];
  const href = (s: CalendarSource) => `/admin/calendars/sources/${encodeURIComponent(s.id)}`;

  function open() {
    act.error = '';
    checkAct.error = '';
    form = { choice: 'caldav', name: '', url: '', username: '', password: '', plugins: [], pluginId: '', found: null, events: 0, selected: [] };
  }

  /** The plugins that provide calendars (loaded when "Plugin" is chosen). */
  async function loadPlugins() {
    const f = form;
    if (!f) return;
    await checkAct.run(async () => {
      f.plugins = await listCalendarPlugins();
      if (!f.plugins.some((p) => p.id === f.pluginId)) f.pluginId = f.plugins[0]?.id ?? '';
      if (f.pluginId && !f.name) f.name = f.plugins.find((p) => p.id === f.pluginId)?.name ?? '';
    });
  }

  /** A change of the connection data invalidates a check. */
  function touched() {
    if (form) form.found = null;
  }

  function chooseKind(choice: SourceChoice) {
    if (!form) return;
    form.choice = choice;
    if (choice === 'plugin') void loadPlugins();
    if (choice === 'icloud' && !form.url) form.url = ICLOUD_URL;
    else if (choice !== 'icloud' && form.url === ICLOUD_URL) form.url = '';
    touched();
  }

  const apiKind = (f: Form) => (f.choice === 'ics' ? 'ics' : f.choice === 'plugin' ? 'plugin' : 'caldav');
  const connectable = (f: Form) => (f.choice === 'plugin' ? f.pluginId !== '' : f.url.trim() !== '');

  async function check() {
    const f = form;
    if (!f) return;
    await checkAct.run(async () => {
      const res =
        f.choice === 'plugin'
          ? await discoverCalendars({ kind: 'plugin', pluginId: f.pluginId })
          : await discoverCalendars({ kind: apiKind(f), url: f.url.trim(), username: f.username, ...(f.password ? { password: f.password } : {}) });
      f.found = res.calendars;
      f.events = res.event_count;
      f.selected = res.calendars.map((c) => c.url);
    });
  }

  function toggle(url: string, on: boolean) {
    if (!form) return;
    form.selected = on ? [...form.selected, url] : form.selected.filter((u) => u !== url);
  }

  async function create(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f || !f.found) return;
    let id = '';
    const ok = await act.run(async () => {
      const created = await createCalendarSource({
        kind: apiKind(f),
        name: f.name.trim(),
        url: f.choice === 'plugin' ? '' : f.url.trim(),
        ...(f.choice === 'plugin' ? { plugin_id: f.pluginId } : {}),
        username: f.choice === 'plugin' ? '' : f.username,
        ...(f.password && f.choice !== 'plugin' ? { password: f.password } : {}),
        interval_min: f.choice === 'plugin' ? 5 : 15,
        // a subscription is its one calendar; the core creates it
        calendars: f.choice === 'ics' ? [] : f.found!.filter((c) => f.selected.includes(c.url))
      });
      id = created.id;
    });
    if (ok) {
      form = null;
      // The core syncs the new source by itself; its page shows the result.
      await goto(`/admin/calendars/sources/${encodeURIComponent(id)}`);
    }
  }

  async function remove(s: CalendarSource) {
    if (await act.run(() => deleteCalendarSource(s.id))) await load();
  }

  const hint = (c: SourceChoice) => t(`admin.calendars.${c}_hint`);
</script>

<svelte:head><title>{t('admin.calendars.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.calendars.title')}</h1>
  <div class="actions">
    <button type="button" onclick={open}>{t('admin.calendars.add_source')}</button>
  </div>
</div>
<p class="meta">{t('admin.calendars.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable
    {columns}
    rows={sources}
    rowKey={(s) => s.id}
    defaultSort={{ key: 'name', dir: 'asc' }}
    caption={t('admin.calendars.title')}
    rowHref={href}
    empty={t('admin.calendars.none')}
  >
    {#snippet cell(s, col, text)}
      {#if col.key === 'name'}<a href={href(s)}>{text}</a>
      {:else if col.key === 'status' && s.last_error}<span class="error">{text}</span>
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(s)}
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.calendars.confirm_delete', { name: s.name }), () => remove(s), t('admin.delete'))}>
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={t('admin.calendars.add_source')} oncancel={() => (form = null)}>
    <form onsubmit={create}>
      <label class="field">
        <span>{t('admin.calendars.kind')}</span>
        <select value={form.choice} onchange={(e) => chooseKind(e.currentTarget.value as SourceChoice)}>
          <option value="icloud">{t('admin.calendars.kinds.icloud')}</option>
          <option value="caldav">{t('admin.calendars.kinds.caldav')}</option>
          <option value="ics">{t('admin.calendars.kinds.ics')}</option>
          <option value="plugin">{t('admin.calendars.kinds.plugin')}</option>
        </select>
      </label>
      <p class="meta">{hint(form.choice)}</p>
      <label class="field"><span>{t('admin.calendars.name')}</span><input bind:value={form.name} required autocomplete="off" /></label>
      {#if form.choice === 'plugin'}
        <label class="field">
          <span>{t('admin.calendars.plugin')}</span>
          <select value={form.pluginId} onchange={(e) => ((form!.pluginId = e.currentTarget.value), touched())}>
            {#each form.plugins as p (p.id)}
              <option value={p.id}>{p.name}{p.available ? '' : ` (${t('admin.calendars.plugin_unavailable')})`}</option>
            {/each}
          </select>
        </label>
        {#if form.plugins.length === 0 && !checkAct.busy}<p class="meta" role="status">{t('admin.calendars.plugin_none')}</p>{/if}
      {:else}
        <label class="field">
          <span>{t('admin.calendars.url')}</span>
          <input type="url" bind:value={form.url} oninput={touched} required autocomplete="off" />
        </label>
        <label class="field">
          <span>{t('admin.calendars.username')}</span>
          <input bind:value={form.username} oninput={touched} autocomplete="off" />
        </label>
        <label class="field">
          <span>{t('admin.calendars.password')}</span>
          <input type="password" bind:value={form.password} oninput={touched} autocomplete="new-password" />
        </label>
      {/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={check} disabled={checkAct.busy || !connectable(form)}>
          {checkAct.busy ? t('admin.calendars.checking') : t('admin.calendars.check')}
        </button>
      </div>
      {#if checkAct.error}<p class="error" role="alert">{checkAct.error}</p>{/if}

      {#if form.found}
        {#if form.choice === 'ics'}
          <p role="status">{form.events === 1 ? t('admin.calendars.ics_events_one') : t('admin.calendars.ics_events', { n: form.events })}</p>
        {:else if form.found.length === 0}
          <p class="meta" role="status">{t('admin.calendars.found_none')}</p>
        {:else}
          <fieldset class="choices">
            <legend>{t('admin.calendars.select_calendars')}</legend>
            {#each [...form.found].sort((a, b) => compareNames(a.name, b.name)) as c (c.url)}
              <label>
                <input type="checkbox" checked={form.selected.includes(c.url)} onchange={(e) => toggle(c.url, e.currentTarget.checked)} />
                {c.name || c.url}
                <span class="meta">({c.writable ? t('admin.calendars.writable') : t('admin.calendars.read_only')})</span>
              </label>
            {/each}
          </fieldset>
        {/if}
      {/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy || !form.found || (form.choice !== 'ics' && form.selected.length === 0)}>{t('admin.calendars.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
