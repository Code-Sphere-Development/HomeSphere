<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { formatDuration } from '$lib/automations';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import ActionMenu, { type MenuItem } from '$lib/components/admin/ActionMenu.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import DurationInput from '$lib/components/automations/DurationInput.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /** Timers (like HA's timer): a duration that counts down, can be paused and survives restarts. */
  interface TimerHelper {
    id: string;
    name: string;
    duration_seconds: number;
    state: 'idle' | 'active' | 'paused';
    remaining_seconds: number;
    finishes_at: string | null;
  }
  interface Form {
    id: string;
    name: string;
    duration: number; // seconds
  }

  let timers = $state<TimerHelper[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<Form | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      timers = (await request<{ timers: TimerHelper[] }>('GET', '/admin/timers')).timers;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  // The remaining time of a running timer counts down on the page.
  let now = $state(Date.now());
  onMount(() => {
    void load();
    const tick = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(tick);
  });
  const remaining = (tm: TimerHelper) =>
    tm.state === 'active' && tm.finishes_at ? Math.max(0, Math.ceil((new Date(tm.finishes_at).getTime() - now) / 1000)) : tm.remaining_seconds;

  const stateText = (tm: TimerHelper) =>
    t(`admin.helpers.timer_${tm.state}`) + (tm.state === 'idle' ? '' : ` (${t('admin.helpers.remaining', { time: formatDuration(remaining(tm)) })})`);
  const columns = [
    { key: 'name', label: t('admin.helpers.name'), sortable: true, value: (tm: TimerHelper) => tm.name },
    { key: 'duration', label: t('admin.helpers.duration'), sortable: true, value: (tm: TimerHelper) => formatDuration(tm.duration_seconds), sortValue: (tm: TimerHelper) => tm.duration_seconds },
    { key: 'state', label: t('admin.helpers.value'), sortable: true, value: stateText, sortValue: (tm: TimerHelper) => tm.state }
  ];

  function open(tm?: TimerHelper) {
    act.error = '';
    form = tm ? { id: tm.id, name: tm.name, duration: tm.duration_seconds } : { id: '', name: '', duration: 300 };
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() => {
      const body = { name: f.name, duration_seconds: f.duration };
      return f.id ? request('PATCH', `/admin/timers/${encodeURIComponent(f.id)}`, body) : request('POST', '/admin/timers', body);
    });
    if (ok) {
      form = null;
      await load();
    }
  }

  async function control(tm: TimerHelper, action: 'start' | 'pause' | 'cancel' | 'finish') {
    if (await act.run(() => request('POST', `/admin/timers/${encodeURIComponent(tm.id)}/${action}`))) await load();
  }

  async function remove(tm: TimerHelper) {
    if (await act.run(() => request('DELETE', `/admin/timers/${encodeURIComponent(tm.id)}`))) await load();
  }
</script>

<div class="head">
  <h2>{t('admin.helpers.timers')}</h2>
  <span class="row">
    <button type="button" class="secondary" onclick={load}>{t('admin.helpers.refresh')}</button>
    <button type="button" onclick={() => open()}>{t('admin.helpers.timer_create')}</button>
  </span>
</div>
<p class="meta intro">{t('admin.helpers.timers_intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={timers} rowKey={(tm) => tm.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.helpers.timers')} empty={t('admin.helpers.timer_none')}>
    {#snippet actions(tm)}
      <button type="button" class="secondary" disabled={act.busy} onclick={() => control(tm, 'start')}>{t(tm.state === 'paused' ? 'admin.helpers.resume' : 'admin.helpers.start')}</button>
      <button type="button" class="secondary" disabled={act.busy || tm.state !== 'active'} onclick={() => control(tm, 'pause')}>{t('admin.helpers.pause')}</button>
      <ActionMenu
        name={tm.name}
        items={[
          { label: t('admin.helpers.cancel_timer'), disabled: act.busy || tm.state === 'idle', onclick: () => control(tm, 'cancel') },
          { label: t('admin.helpers.finish'), disabled: act.busy || tm.state === 'idle', onclick: () => control(tm, 'finish') },
          { label: t('admin.edit'), onclick: () => open(tm) },
          { label: t('admin.delete'), danger: true, onclick: () => confirm.ask(t('admin.helpers.confirm_delete_timer', { name: tm.name }), () => remove(tm), t('admin.delete')) }
        ]}
      />
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.helpers.timer_edit') : t('admin.helpers.timer_create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.helpers.name')}</span><input bind:value={form.name} required maxlength="80" autocomplete="off" /></label>
      <DurationInput bind:seconds={form.duration} label={t('admin.helpers.duration')} units={['seconds', 'minutes', 'hours', 'days']} />
      <p class="meta">{t('admin.helpers.timer_hint')}</p>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy || form.duration < 1}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    margin: var(--space-5) 0 var(--space-3);
  }
  .head h2 {
    margin: 0;
  }
  .row {
    display: flex;
    gap: var(--space-2);
  }
  .intro {
    margin: calc(-1 * var(--space-1)) 0 var(--space-3);
  }
</style>
