<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import ActionMenu, { type MenuItem } from '$lib/components/admin/ActionMenu.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { EditorEnv, setEnv } from '$lib/components/automations/env.svelte';
  import {
    deleteAutomation,
    hasProblem,
    isTemplateRule,
    listAutomations,
    problemRuleIds,
    resultLabel,
    resultTone,
    resumeAutomation,
    setAutomationEnabled,
    summarizeRule,
    type Automation
  } from '$lib/automations';
  import { errorMessage } from '$lib/errors';
  import { loadHealth } from '$lib/health';
  import { haImportAvailable } from '$lib/haimport';
  import { formatDate, locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';

  const env = new EditorEnv();
  setEnv(env);
  const act = new Act();
  const confirm = new Confirmer();

  let rules = $state<Automation[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let status = $state<'all' | 'active' | 'inactive' | 'paused' | 'problems'>('all');
  /** Rules an open health problem names (best effort: without health the filter uses the rest). */
  let problemIds = $state(new Set<string>());
  let kind = $state<'all' | 'event' | 'state'>('all');

  async function load() {
    try {
      rules = await listAutomations();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
    try {
      problemIds = problemRuleIds((await loadHealth()).problems);
    } catch {
      /* the list works without */
    }
  }
  onMount(() => {
    void load();
    // The summaries need the names; without them the list still works.
    env.load().catch(() => {});
  });

  const pausedOf = (a: Automation) => a.paused_reason !== '';
  /** Built-in defaults not switched on yet: a separate section, not part of the live list. */
  const templates = $derived(rules.filter(isTemplateRule));
  const shown = $derived(
    rules.filter(
      (a) =>
        !isTemplateRule(a) &&
        (kind === 'all' || a.kind === kind) &&
        (status === 'all' ||
          (status === 'active' && a.enabled && !pausedOf(a)) ||
          (status === 'inactive' && !a.enabled) ||
          (status === 'paused' && pausedOf(a)) ||
          (status === 'problems' && hasProblem(a, problemIds)))
    )
  );
  /** Rules that are not templates: without any, the list is an explained empty state (filters are meaningless then). */
  const liveCount = $derived(rules.filter((a) => !isTemplateRule(a)).length);
  const resetFilters = () => {
    status = 'all';
    kind = 'all';
  };
  const ownerName = (a: Automation) => env.users.find((u) => u.id === a.owner_user_id)?.display_name ?? '';
  const statusText = (a: Automation) =>
    pausedOf(a)
      ? t('automations.status.paused')
      : !a.enabled
        ? t('automations.status.inactive')
        : a.locked
          ? t('automations.status.locked')
          : t('automations.status.active');
  const lastRunText = (a: Automation) =>
    a.last_run_at ? `${formatDate(new Date(a.last_run_at))} · ${resultLabel(a.last_result)}` : t('automations.status.never_ran');
  const summary = (a: Automation) => summarizeRule(env.refs, a.kind, a.definition);

  // $locale: the labels follow a change of the language.
  const columns = $derived.by(() => {
    void $locale;
    return [
      { key: 'name', label: t('automations.fields.name'), sortable: true, value: (a: Automation) => a.name },
      { key: 'kind', label: t('automations.fields.kind'), sortable: true, value: (a: Automation) => t(`automations.kinds.${a.kind}`) },
      { key: 'status', label: t('automations.status.title'), sortable: true, value: statusText },
      { key: 'last_run', label: t('automations.status.last_run'), sortable: true, value: lastRunText, sortValue: (a: Automation) => a.last_run_at ?? '' },
      { key: 'owner', label: t('automations.fields.owner'), sortable: true, value: ownerName }
    ];
  });

  const templateColumns = $derived.by(() => {
    void $locale;
    return [
      { key: 'name', label: t('automations.fields.name'), sortable: true, value: (a: Automation) => a.name },
      { key: 'kind', label: t('automations.fields.kind'), sortable: true, value: (a: Automation) => t(`automations.kinds.${a.kind}`) }
    ];
  });
  /** The template the adoption dialog is open for. */
  let adopting = $state<Automation | null>(null);
  const openAdopt = (a: Automation) => {
    act.error = '';
    adopting = a;
  };
  const adopt = async () => {
    const a = adopting;
    if (!a) return;
    if (await act.run(() => setAutomationEnabled(a.id, true))) {
      adopting = null;
      await load();
    }
  };

  /** Edit and delete sit in the "⋯" menu, so the row's main action stands alone; deleting still asks in a dialog. */
  const rowMenu = (a: Automation): MenuItem[] => [
    { label: t('admin.edit'), href: `/admin/automations/${a.id}` },
    { label: t('admin.delete'), danger: true, onclick: () => confirm.ask(t('automations.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete')) }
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

<div class="row bar filters">
  <a class="btn" href="/admin/automations/new?kind=event">+ {t('automations.new_event')}</a>
  <a class="btn secondary" href="/admin/automations/new?kind=state">+ {t('automations.new_state')}</a>
  {#if haImportAvailable($app.plugins)}
    <a class="btn secondary" href="/admin/ha-import">{t('automations.import_from_ha')}</a>
  {/if}
  <span class="grow"></span>
  {#if liveCount > 0}
  <label class="field inline">
    <span>{t('automations.status.title')}</span>
    <select bind:value={status}>
      <option value="all">{t('admin.all')}</option>
      <option value="active">{t('automations.status.active')}</option>
      <option value="inactive">{t('automations.status.inactive')}</option>
      <option value="paused">{t('automations.status.paused')}</option>
      <option value="problems">{t('automations.status.problems')}</option>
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
  {/if}
</div>

{#if loaded}
  <DataTable {columns} rows={shown} rowKey={(a) => a.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.automations.title')} searchable filtered={liveCount > 0} onreset={resetFilters} emptyTitle={t('automations.empty_title')} empty={templates.length > 0 ? t('automations.empty_with_templates') : t('automations.empty_no_templates')}>
    {#snippet cell(a, col, text)}
      {#if col.key === 'name'}
        <a class="name" href="/admin/automations/{a.id}">{a.name}</a>
        {#if a.default_id}<span class="ae-badge" title={t('automations.default_hint')}>{t('automations.default_badge')}</span>{/if}
        {#if a.paused_reason}<span class="ae-badge ae-warn">{t('automations.status.paused')}</span>{/if}
        <div class="meta summary">{summary(a)}</div>
      {:else if col.key === 'status'}
        <span class="ae-badge" class:ae-ok={a.enabled && !a.paused_reason && !a.locked} class:ae-warn={!!a.paused_reason || (a.enabled && a.locked)}>{text}</span>
        {#if problemIds.has(a.id)}<span class="ae-badge ae-warn">{t('automations.status.health_problem')}</span>{/if}
      {:else if col.key === 'last_run'}
        {#if a.last_run_at}
          <span class="meta">{formatDate(new Date(a.last_run_at))}</span>
          <span
            class="ae-badge"
            class:ae-ok={resultTone(a.last_result) === 'ok'}
            class:ae-warn={resultTone(a.last_result) === 'warn'}
            class:ae-problem={resultTone(a.last_result) === 'problem'}>{resultLabel(a.last_result)}</span
          >
        {:else}<span class="meta">{text}</span>{/if}
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(a)}
      {#if a.paused_reason}<button type="button" class="secondary" disabled={act.busy} onclick={() => resume(a)}>{t('automations.resume')}</button>{/if}
      <button type="button" class:secondary={a.enabled || !a.default_id} disabled={act.busy} onclick={() => toggle(a)}>
        {a.enabled ? t('automations.disable') : a.default_id ? t('automations.enable_default') : t('automations.enable')}
      </button>
      <ActionMenu name={a.name} items={rowMenu(a)} />
    {/snippet}
  </DataTable>
  {#if templates.length > 0}
    <section class="templates" aria-labelledby="tpl-h">
      <h2 id="tpl-h">{t('automations.templates.title')}</h2>
      <p class="meta">{t('automations.templates.intro')}</p>
      <DataTable
        columns={templateColumns}
        rows={templates}
        rowKey={(a) => a.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        caption={t('automations.templates.title')}
        empty={t('automations.templates.none')}
      >
        {#snippet cell(a, col, text)}
          {#if col.key === 'name'}
            <a class="name" href="/admin/automations/{a.id}">{a.name}</a>
            <span class="ae-badge" title={t('automations.templates.badge_hint')}>{t('automations.templates.badge')}</span>
            {#if a.description}<div class="meta summary">{a.description}</div>{/if}
            <div class="meta summary">{summary(a)}</div>
          {:else}{text}{/if}
        {/snippet}
        {#snippet actions(a)}
          <button type="button" disabled={act.busy} aria-label={`${t('automations.templates.adopt')}: ${a.name}`} onclick={() => openAdopt(a)}>{t('automations.templates.adopt')}</button>
          <ActionMenu name={a.name} items={rowMenu(a)} />
        {/snippet}
      </DataTable>
    </section>
  {/if}
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if adopting}
  <Dialog title={t('automations.templates.adopt_title', { name: adopting.name })} oncancel={() => (adopting = null)}>
    <p>{adopting.description || summary(adopting)}</p>
    <p class="meta">{t('automations.templates.adopt_hint')}</p>
    {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
    <div class="row">
      <button type="button" disabled={act.busy} onclick={adopt}>{t('automations.templates.adopt_confirm')}</button>
      <button type="button" class="secondary" onclick={() => (adopting = null)}>{t('common.cancel')}</button>
    </div>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .bar {
    margin-block-start: var(--space-3);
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
  .templates {
    margin-block-start: var(--space-6, 2rem);
    border-top: 1px dashed var(--color-border-subtle);
    padding-block-start: var(--space-4);
  }
  .templates h2 {
    color: var(--color-text-muted);
  }
  .templates .name {
    font-weight: 500;
    color: var(--color-text-muted);
  }
  .summary {
    margin-top: var(--space-1);
    max-width: 44rem;
  }
</style>
