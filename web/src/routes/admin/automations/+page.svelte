<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import { EditorEnv, setEnv } from '$lib/components/automations/env.svelte';
  import { deleteAutomation, listAutomations, resumeAutomation, setAutomationEnabled, summarizeRule, type Automation } from '$lib/automations';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';

  const env = new EditorEnv();
  setEnv(env);
  const act = new Act();
  const confirm = new Confirmer();

  let rules = $state<Automation[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let status = $state<'all' | 'active' | 'inactive' | 'paused'>('all');
  let kind = $state<'all' | 'event' | 'state'>('all');

  async function load() {
    try {
      rules = await listAutomations();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(() => {
    void load();
    // The summaries need the names; without them the list still works.
    env.load().catch(() => {});
  });

  const pausedOf = (a: Automation) => a.paused_reason !== '';
  const shown = $derived(
    rules.filter(
      (a) =>
        (kind === 'all' || a.kind === kind) &&
        (status === 'all' || (status === 'active' && a.enabled && !pausedOf(a)) || (status === 'inactive' && !a.enabled) || (status === 'paused' && pausedOf(a)))
    )
  );
  const ownerName = (a: Automation) => env.users.find((u) => u.id === a.owner_user_id)?.display_name ?? '';
  const statusText = (a: Automation) => (pausedOf(a) ? t('automations.status.paused') : a.enabled ? t('automations.status.active') : t('automations.status.inactive'));
  const summary = (a: Automation) => summarizeRule(env.refs, a.kind, a.definition);

  const columns = [
    { key: 'name', label: t('automations.fields.name'), sortable: true, value: (a: Automation) => a.name },
    { key: 'kind', label: t('automations.fields.kind'), sortable: true, value: (a: Automation) => t(`automations.kinds.${a.kind}`) },
    { key: 'status', label: t('automations.status.title'), sortable: true, value: statusText },
    { key: 'owner', label: t('automations.fields.owner'), sortable: true, value: ownerName }
  ];

  const toggle = async (a: Automation) => {
    if (await act.run(() => setAutomationEnabled(a.id, !a.enabled))) await load();
  };
  const resume = async (a: Automation) => {
    if (await act.run(() => resumeAutomation(a.id))) await load();
  };
  const remove = async (a: Automation) => {
    if (await act.run(() => deleteAutomation(a.id))) await load();
  };
</script>

<svelte:head><title>{t('admin.automations.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.automations.title')}</h1>
<p class="meta">{t('automations.list_intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

<div class="row bar">
  <a class="btn" href="/admin/automations/new?kind=event">+ {t('automations.new_event')}</a>
  <a class="btn secondary" href="/admin/automations/new?kind=state">+ {t('automations.new_state')}</a>
  <a class="btn secondary" href="/admin/ha-import">{t('automations.import_from_ha')}</a>
  <span class="grow"></span>
  <label class="field inline">
    <span>{t('automations.status.title')}</span>
    <select bind:value={status}>
      <option value="all">{t('admin.all')}</option>
      <option value="active">{t('automations.status.active')}</option>
      <option value="inactive">{t('automations.status.inactive')}</option>
      <option value="paused">{t('automations.status.paused')}</option>
    </select>
  </label>
  <label class="field inline">
    <span>{t('automations.fields.kind')}</span>
    <select bind:value={kind}>
      <option value="all">{t('admin.all')}</option>
      <option value="event">{t('automations.kinds.event')}</option>
      <option value="state">{t('automations.kinds.state')}</option>
    </select>
  </label>
</div>

{#if loaded}
  <DataTable {columns} rows={shown} rowKey={(a) => a.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.automations.title')} searchable empty={t('automations.none')}>
    {#snippet cell(a, col, text)}
      {#if col.key === 'name'}
        <a class="name" href="/admin/automations/{a.id}">{a.name}</a>
        {#if a.default_id}<span class="ae-badge" title={t('automations.default_hint')}>{t('automations.default_badge')}</span>{/if}
        {#if a.paused_reason}<span class="ae-badge ae-warn">{t('automations.status.paused')}</span>{/if}
        <div class="meta summary">{summary(a)}</div>
      {:else if col.key === 'status'}
        <span class="ae-badge" class:ae-ok={a.enabled && !a.paused_reason} class:ae-warn={!!a.paused_reason}>{text}</span>
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(a)}
      {#if a.paused_reason}<button type="button" class="secondary" disabled={act.busy} onclick={() => resume(a)}>{t('automations.resume')}</button>{/if}
      <button type="button" class:secondary={a.enabled || !a.default_id} disabled={act.busy} onclick={() => toggle(a)}>
        {a.enabled ? t('automations.disable') : a.default_id ? t('automations.enable_default') : t('automations.enable')}
      </button>
      <a class="btn secondary" href="/admin/automations/{a.id}">{t('admin.edit')}</a>
      <button type="button" class="danger" onclick={() => confirm.ask(t('automations.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<ConfirmHost c={confirm} />

<style>
  .bar {
    margin: var(--space-3) 0;
  }
  .grow {
    flex: 1 1 auto;
  }
  .btn {
    display: inline-block;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 600;
    text-decoration: none;
  }
  .btn.secondary {
    background: var(--color-surface-raised);
    color: var(--color-text);
    border: 1px solid var(--color-border);
  }
  .name {
    font-weight: 600;
    color: var(--color-text);
  }
  .summary {
    margin-top: var(--space-1);
    max-width: 44rem;
  }
</style>
