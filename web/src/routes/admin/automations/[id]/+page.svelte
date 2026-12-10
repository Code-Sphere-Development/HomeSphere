<script lang="ts">
  import { onMount } from 'svelte';
  import { beforeNavigate, goto } from '$app/navigation';
  import { page } from '$app/state';
  import '$lib/components/automations/editor.css';
  import { Act } from '$lib/admin/act.svelte';
  import AllowSecuritySwitch from '$lib/components/automations/AllowSecuritySwitch.svelte';
  import ActionList from '$lib/components/automations/ActionList.svelte';
  import ConditionEditor from '$lib/components/automations/ConditionEditor.svelte';
  import { EditorEnv, setEnv } from '$lib/components/automations/env.svelte';
  import StateRuleEditor from '$lib/components/automations/StateRuleEditor.svelte';
  import TraceView from '$lib/components/automations/TraceView.svelte';
  import TriggerEditor from '$lib/components/automations/TriggerEditor.svelte';
  import {
    createAutomation,
    baselineWithEnabled,
    blockingIssues,
    describeTrigger,
    draftOf,
    dryRun,
    getAutomation,
    isDirty,
    issueMessage,
    listTraces,
    newDraft,
    newNode,
    normalizeStateTargets,
    OVERRIDE_KINDS,
    patchAutomation,
    resumeAutomation,
    RUN_MODES,
    savePayload,
    serverIssue,
    setAutomationEnabled,
    simulatedTrigger,
    summarizeRule,
    TRIGGER_TYPES,
    validateDraft,
    type Automation,
    type Draft,
    type Issue,
    type Override,
    type RuleKind,
    type Trace
  } from '$lib/automations';
  import { ApiError } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { app } from '$lib/stores/app';

  const env = new EditorEnv();
  setEnv(env);
  const act = new Act();

  const id = $derived(page.params.id ?? 'new');
  const isNew = $derived(id === 'new');

  let draft = $state<Draft | null>(null);
  let stored = $state<Automation | null>(null);
  let baseline = $state('');
  let loadError = $state('');
  let conflict = $state(false);
  let saved = $state(false);
  let serverIssues = $state<Issue[]>([]);
  let showIssues = $state(false);

  let traces = $state<Trace[]>([]);
  let tracesLoaded = $state(false);
  let tracesError = $state('');
  let dry = $state<Trace | null>(null);
  let dryTrigger = $state('first');
  const dryAct = new Act();

  const me = $derived($app.me);
  const dirty = $derived(isDirty(draft, baseline));

  const allLocal = $derived(
    draft
      ? validateDraft(draft, {
          ownerIsAdmin: env.ownerIsAdmin,
          // A list that could not be loaded must not make references look unknown.
          refs: {
            capability: env.loaded.caps ? (cid) => env.cap(cid) : undefined,
            modeExists: env.loaded.modes ? (mid) => env.modes.some((m) => m.id === mid) : undefined,
            personExists: env.loaded.persons ? (pid) => env.persons.some((p) => p.id === pid) : undefined,
            userExists: env.loaded.users ? (uid) => env.users.some((u) => u.id === uid) : undefined,
            taskListExists: env.loaded.taskLists ? (lid) => env.taskLists.some((l) => l.id === lid) : undefined,
            calendarExists: env.loaded.calendars ? (cid) => env.calendars.some((c) => c.id === cid) : undefined,
            automationExists: env.loaded.automations ? (aid) => env.automations.some((a) => a.id === aid) : undefined,
            timerExists: env.loaded.timers ? (tid) => env.timers.some((x) => x.id === tid) : undefined,
            areaExists: env.loaded.areas ? (rid) => env.areas.some((a) => a.id === rid) : undefined
          }
        })
      : []
  );
  // Only what the core would reject blocks saving; hints (warnings) never do.
  const localIssues = $derived(blockingIssues(allLocal));
  const warnings = $derived(allLocal.filter((i) => i.warning));
  $effect(() => {
    env.issues = [...allLocal, ...serverIssues];
  });
  $effect(() => {
    env.isAdmin = !!me?.is_admin;
    const owner = draft?.owner_user_id;
    // Unknown (users not loaded): do not block, the core decides.
    env.ownerIsAdmin = owner === me?.id ? !!me?.is_admin : (env.isEnabledAdmin(owner) ?? true);
    env.allowSecurity = draft?.allow_security ?? false;
    env.ruleKind = draft?.kind ?? 'event';
    env.ruleId = draft?.id ?? '';
    env.triggerIds = draft?.kind === 'event' ? ((draft.definition.triggers ?? []) as { id?: unknown }[]).map((n) => (typeof n.id === 'string' ? n.id : '')).filter(Boolean) : [];
  });
  // A finding the core reported goes away when the draft changes.
  $effect(() => {
    JSON.stringify(draft);
    serverIssues = [];
  });
  $effect(() => {
    if (dirty) saved = false;
  });

  const summary = $derived(draft ? summarizeRule(env.refs, draft.kind, draft.definition) : '');
  const baseIssues = (fields: string[]) => env.issues.filter((i) => fields.some((f) => i.path === f || i.path.startsWith(`${f}.`)));

  function adopt(a: Automation) {
    stored = a;
    const d = draftOf(a);
    if (d.kind === 'state') normalizeStateTargets(d.definition);
    draft = d;
    baseline = JSON.stringify(d);
  }

  async function load() {
    loadError = '';
    conflict = false;
    try {
      await env.load();
    } catch (e) {
      loadError = errorMessage(e);
    }
    if (isNew) {
      const kind: RuleKind = page.url.searchParams.get('kind') === 'state' ? 'state' : 'event';
      const d = newDraft(kind, me?.id ?? '');
      draft = d;
      baseline = JSON.stringify(d);
      stored = null;
      return;
    }
    try {
      adopt(await getAutomation(id));
      void loadTraces();
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(() => void load());

  async function loadTraces() {
    if (isNew) return;
    tracesError = '';
    try {
      traces = await listTraces(id);
    } catch (e) {
      tracesError = errorMessage(e);
    }
    tracesLoaded = true;
  }

  beforeNavigate((nav) => {
    if (dirty && !nav.willUnload && !window.confirm(t('automations.leave_unsaved'))) nav.cancel();
  });

  async function save(e: Event) {
    e.preventDefault();
    const d = draft;
    if (!d) return;
    showIssues = true;
    if (localIssues.length > 0) return;
    conflict = false;
    let result: Automation | undefined;
    const ok = await act.run(async () => {
      try {
        const body = savePayload(d, { isAdmin: !!me?.is_admin });
        result = d.id ? await patchAutomation(d.id, body) : await createAutomation(body);
      } catch (err) {
        const i = serverIssue(err);
        if (i) serverIssues = [i];
        if (err instanceof ApiError && err.code === 'automation_conflict') conflict = true;
        throw err;
      }
    });
    if (ok && result) {
      const wasNew = !d.id;
      adopt(result);
      saved = true;
      if (wasNew) await goto(`/admin/automations/${result.id}`, { replace: true, reset: false });
    }
  }

  async function reload() {
    await load();
    showIssues = false;
  }

  const toggleEnabled = async () => {
    if (!stored) return;
    let r: Automation | undefined;
    if (await act.run(async () => (r = await setAutomationEnabled(stored!.id, !stored!.enabled))) && r) {
      stored = { ...stored, enabled: r.enabled, revision: r.revision };
      if (draft) draft.enabled = r.enabled;
      baseline = baselineWithEnabled(baseline, r.enabled);
    }
  };
  const resume = async () => {
    if (stored && (await act.run(() => resumeAutomation(stored!.id)))) await reload();
  };

  // --- Probelauf ---
  const triggers = $derived(draft && draft.kind === 'event' ? ((draft.definition.triggers ?? []) as { type: string }[]) : []);
  // The chosen trigger is an index: a trigger added or removed makes it
  // point elsewhere, so the choice goes back to the first one.
  $effect(() => {
    void triggers.length;
    dryTrigger = 'first';
  });
  async function runDry() {
    if (!draft) return;
    dry = null;
    const d = draft;
    const idx = Number(dryTrigger);
    const chosen = dryTrigger === 'first' ? undefined : triggers[idx];
    const info = chosen ? simulatedTrigger(chosen as never, idx) : null;
    await dryAct.run(async () => {
      try {
        dry = await dryRun(d, info);
      } catch (err) {
        const i = serverIssue(err);
        if (i) serverIssues = [i];
        throw err;
      }
    });
  }

  // --- Definition lists ---
  const addTrigger = (e: Event) => {
    const sel = e.currentTarget as HTMLSelectElement;
    if (sel.value && draft) draft.definition.triggers = [...draft.definition.triggers, newNode('trigger', sel.value)];
    sel.value = '';
  };
  const removeTrigger = (i: number) => draft && (draft.definition.triggers = draft.definition.triggers.filter((_: unknown, k: number) => k !== i));
  const addCondition = () => draft && (draft.definition.conditions = [...(draft.definition.conditions ?? []), newNode('condition', 'state')]);
  const removeCondition = (i: number) => draft && (draft.definition.conditions = draft.definition.conditions.filter((_: unknown, k: number) => k !== i));

  // --- Erweitert ---
  function setOverrideKind(e: Event) {
    if (!draft) return;
    const kind = (e.currentTarget as HTMLSelectElement).value as Override['kind'];
    draft.override = kind === 'minutes' ? { kind, value: 60 } : kind === 'until_time' ? { kind, value: '22:00' } : kind === 'until_mode' ? { kind, value: env.modes[0]?.id ?? '' } : { kind };
  }
  const advancedOpen = $derived(
    !!draft && (draft.description !== '' || draft.run_mode !== 'queued' || draft.allow_security || baseIssues(['override', 'run_mode', 'queue_limit', 'description', 'owner_user_id']).length > 0)
  );
</script>

<svelte:head><title>{draft?.name || t('automations.new_title')}</title></svelte:head>


{#if loadError}
  <p class="error" role="alert">{loadError}</p>
  <button type="button" class="secondary" onclick={load}>{t('common.retry')}</button>
{/if}

{#if draft}
  <form onsubmit={save} novalidate class="editor">
    <header class="top">
      <label class="field title">
        <span>{t('automations.fields.name')}</span>
        <input bind:value={draft.name} maxlength="100" autocomplete="off" placeholder={t('automations.name_placeholder')} aria-invalid={baseIssues(['name']).length ? 'true' : undefined} />
        {#each baseIssues(['name']) as i (i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
      </label>
      <div class="row badges">
        <span class="ae-badge">{t(`automations.kinds.${draft.kind}`)}</span>
        {#if stored?.default_id}<span class="ae-badge" title={t('automations.default_hint')}>{t('automations.default_badge')}</span>{/if}
        {#if stored?.paused_reason}
          <span class="ae-badge ae-warn">{t('automations.status.paused')}</span>
          <button type="button" class="secondary" onclick={resume} disabled={act.busy}>{t('automations.resume')}</button>
        {/if}
        {#if stored}
          <span class="ae-badge" class:ae-ok={stored.enabled}>{stored.enabled ? t('automations.status.active') : t('automations.status.inactive')}</span>
          <button type="button" class="secondary" onclick={toggleEnabled} disabled={act.busy}>{stored.enabled ? t('automations.disable') : t('automations.enable')}</button>
        {:else}
          <label class="field inline"><input type="checkbox" bind:checked={draft.enabled} /> {t('automations.enable_after_save')}</label>
        {/if}
      </div>
    </header>

    <p class="card summary" aria-live="polite"><strong>{t('automations.summary')}</strong> {summary}</p>
    {#if stored?.paused_reason}<p class="meta warn">{t('automations.paused_hint')}</p>{/if}

    {#if draft.kind === 'event'}
      <section class="card ae-section" aria-labelledby="h-trig">
        <h2 id="h-trig">{t('automations.triggers')}</h2>
        <p class="meta">{t('automations.triggers_hint')}</p>
        <div class="ae-list">
          {#each draft.definition.triggers as _, i (i)}
            <TriggerEditor bind:node={draft.definition.triggers[i]} path="triggers[{i}]" onremove={() => removeTrigger(i)} removable={draft.definition.triggers.length > 1} />
          {/each}
        </div>
        <select onchange={addTrigger} aria-label={t('automations.add_trigger')}>
          <option value="">+ {t('automations.add_trigger')}</option>
          {#each TRIGGER_TYPES as ty (ty)}<option value={ty}>{t(`automations.trigger_types.${ty}`)}</option>{/each}
        </select>
        {#each baseIssues(['triggers']).filter((i) => i.path === 'triggers') as i (i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
      </section>

      <section class="card ae-section" aria-labelledby="h-cond">
        <h2 id="h-cond">{t('automations.conditions')}</h2>
        <p class="meta">{t('automations.conditions_hint')}</p>
        <div class="ae-list">
          {#each draft.definition.conditions ?? [] as _, i (i)}
            <ConditionEditor bind:node={draft.definition.conditions[i]} path="conditions[{i}]" onremove={() => removeCondition(i)} />
          {/each}
        </div>
        <div><button type="button" class="secondary" onclick={addCondition}>+ {t('automations.add_condition')}</button></div>
      </section>

      <section class="card ae-section" aria-labelledby="h-act">
        <h2 id="h-act">{t('automations.actions')}</h2>
        <p class="meta">{t('automations.actions_hint')}</p>
        <ActionList bind:actions={draft.definition.actions} path="actions" />
        {#each baseIssues(['actions']).filter((i) => i.path === 'actions') as i (i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
      </section>
    {:else}
      <StateRuleEditor bind:definition={draft.definition} />
    {/if}

    <details class="card ae-adv adv" open={advancedOpen}>
      <summary><strong>{t('automations.advanced_settings')}</strong></summary>
      <div class="ae-section">
        <label class="field">
          <span>{t('automations.fields.description')}</span>
          <textarea rows="2" bind:value={draft.description} maxlength="2000"></textarea>
        </label>
        <div class="ae-grid">
          <label class="field">
            <span>{t('automations.fields.owner')}</span>
            <select bind:value={draft.owner_user_id}>
              {#each [...env.users].sort((a, b) => a.display_name.localeCompare(b.display_name)) as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
            </select>
            <span class="meta">{t('automations.owner_hint')}</span>
            {#each baseIssues(['owner_user_id']) as i (i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
          </label>
          <label class="field">
            <span>{t('automations.fields.run_mode')}</span>
            <select bind:value={draft.run_mode}>
              {#each RUN_MODES as m (m)}<option value={m}>{t(`automations.run_modes.${m}`)}</option>{/each}
            </select>
            <span class="meta">{t(`automations.run_mode_hint.${draft.run_mode}`)}</span>
          </label>
          {#if draft.run_mode === 'queued'}
            <label class="field">
              <span>{t('automations.fields.queue_limit')}</span>
              <input type="number" min="1" max="100" step="1" bind:value={draft.queue_limit} aria-invalid={baseIssues(['queue_limit']).length ? 'true' : undefined} />
              {#each baseIssues(['queue_limit']) as i (i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
            </label>
          {/if}
        </div>

        <fieldset class="choices ovr">
          <legend>{t('automations.fields.override')}</legend>
          <label class="field">
            <span>{t('automations.override_kind')}</span>
            <select value={draft.override.kind} onchange={setOverrideKind}>
              {#each OVERRIDE_KINDS as k (k)}<option value={k}>{t(`automations.override_kinds.${k}`)}</option>{/each}
            </select>
          </label>
          {#if draft.override.kind === 'minutes'}
            <label class="field">
              <span>{t('automations.dur.unit_minutes')}</span>
              <input type="number" min="1" step="1" value={draft.override.value} oninput={(e) => draft && (draft.override = { kind: 'minutes', value: Number(e.currentTarget.value) })} />
            </label>
          {:else if draft.override.kind === 'until_time'}
            <label class="field">
              <span>{t('automations.fields.at')}</span>
              <input type="time" value={draft.override.value} oninput={(e) => draft && (draft.override = { kind: 'until_time', value: e.currentTarget.value })} />
            </label>
          {:else if draft.override.kind === 'until_mode'}
            <label class="field">
              <span>{t('automations.fields.mode_id')}</span>
              <select value={draft.override.value} onchange={(e) => draft && (draft.override = { kind: 'until_mode', value: e.currentTarget.value })}>
                {#each [...env.modes].sort((a, b) => a.name.localeCompare(b.name)) as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
              </select>
            </label>
          {/if}
          <span class="meta">{t('automations.override_hint')}</span>
          {#each baseIssues(['override']) as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
        </fieldset>

        {#if me?.is_admin}
          <AllowSecuritySwitch checked={draft.allow_security} onchange={(on) => draft && (draft.allow_security = on)} />
        {/if}
      </div>
    </details>

    {#if conflict}
      <p class="error" role="alert">
        {t('errors.automation_conflict')}
        <button type="button" class="secondary" onclick={reload}>{t('automations.reload')}</button>
      </p>
    {:else if act.error}
      <p class="error" role="alert">{act.error}</p>
    {/if}
    {#if warnings.length > 0}
      <div class="meta warn">
        <strong>{t('automations.warnings_title')}</strong>
        <ul>{#each warnings as i (i.path + i.code)}<li><span class="ae-code">{i.path}</span>: {issueMessage(i)}</li>{/each}</ul>
      </div>
    {/if}
    {#if showIssues && localIssues.length > 0}
      <div class="error" role="alert">
        <strong>{t('automations.fix_first', { count: localIssues.length })}</strong>
        <ul>{#each localIssues as i (i.path + i.code)}<li><span class="ae-code">{i.path}</span>: {issueMessage(i)}</li>{/each}</ul>
      </div>
    {/if}

    <div class="savebar">
      <span class="meta" role="status">{saved ? t('common.saved') : dirty ? t('automations.unsaved') : ''}</span>
      <a class="btn secondary" href="/admin/automations">{t('common.cancel')}</a>
      <button type="submit" disabled={act.busy || (!dirty && !isNew)}>{t('common.save')}</button>
    </div>
  </form>

  <section class="card ae-section" aria-labelledby="h-dry">
    <h2 id="h-dry">{t('automations.dry_run')}</h2>
    {#if draft.kind === 'event'}
      <p class="meta">{t('automations.dry_run_hint')}</p>
      <div class="row">
        <label class="field">
          <span>{t('automations.dry_run_trigger')}</span>
          <select bind:value={dryTrigger}>
            <option value="first">{t('automations.dry_run_first')}</option>
            {#each triggers as tr, i (i)}<option value={String(i)}>{i + 1}. {describeTrigger(env.refs, tr as never)}</option>{/each}
          </select>
        </label>
        <button type="button" onclick={runDry} disabled={dryAct.busy || localIssues.length > 0}>{t('automations.dry_run_start')}</button>
      </div>
      {#if localIssues.length > 0}<p class="meta">{t('automations.dry_run_invalid')}</p>{/if}
      {#if dryAct.error}<p class="error" role="alert">{dryAct.error}</p>{/if}
      {#if dry}<TraceView traces={[dry]} sorted={false} expandFirst />{/if}
    {:else}
      <p class="meta">{t('automations.dry_run_state_rule')}</p>
    {/if}
  </section>

  {#if stored}
    <section class="card ae-section" aria-labelledby="h-trace">
      <div class="row">
        <h2 id="h-trace">{t('automations.trace.title')}</h2>
        <span class="ae-spacer"></span>
        <button type="button" class="secondary" onclick={loadTraces}>{t('automations.trace.refresh')}</button>
      </div>
      <p class="meta">{t('automations.trace.hint')}</p>
      {#if tracesError}<p class="error" role="alert">{tracesError}</p>{/if}
      {#if tracesLoaded}<TraceView {traces} />{:else}<p class="meta">{t('common.loading')}</p>{/if}
    </section>
  {/if}
{:else if !loadError}
  <p class="meta">{t('common.loading')}</p>
{/if}


<style>
  .editor {
    display: grid;
    gap: var(--space-4);
    padding-bottom: var(--space-4);
  }
  section.card {
    margin-top: var(--space-4);
  }
  .editor section.card {
    margin-top: 0;
  }
  .top {
    display: grid;
    gap: var(--space-2);
  }
  .title input {
    font-size: var(--font-size-l);
    font-weight: 600;
  }
  .badges {
    align-items: center;
  }
  .summary {
    margin: 0;
    background: var(--color-surface-sunken);
    overflow-wrap: anywhere;
  }
  .adv > summary {
    cursor: pointer;
  }
  .ovr {
    display: grid;
    gap: var(--space-2);
  }
  .savebar {
    position: sticky;
    bottom: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-2);
    padding: var(--space-3) 0 max(var(--space-3), env(safe-area-inset-bottom));
    background: var(--color-bg);
    border-top: 1px solid var(--color-border);
  }
  .savebar .meta {
    margin-right: auto;
  }
  .btn {
    display: inline-block;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    font-weight: 600;
    text-decoration: none;
  }
  .btn.secondary {
    background: var(--color-surface-raised);
    color: var(--color-text);
    border: 1px solid var(--color-border);
  }
  .meta.warn {
    color: var(--color-warn);
  }
</style>
