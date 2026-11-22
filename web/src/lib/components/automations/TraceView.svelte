<script lang="ts">
  import './editor.css';
  import { formatDate, t } from '$lib/i18n';
  import {
    describeTraceTrigger,
    newestFirst,
    reasonLabel,
    resultLabel,
    resultTone,
    splitTraceError,
    stepResultLabel,
    stepTypeLabel,
    type SummaryRefs,
    type Trace,
    type TraceStep
  } from '$lib/automations';
  import { getEnv } from './env.svelte';

  /**
   * The runs of a rule, newest first, each expandable to its steps: what
   * triggered it, which conditions were evaluated with which values, which
   * actions ran and what came of them. Results the UI does not know are shown
   * with a generic label and the code, never as a raw key.
   */
  let {
    traces,
    refs,
    sorted = true,
    expandFirst = false,
    empty = ''
  }: { traces: Trace[]; refs?: SummaryRefs; sorted?: boolean; expandFirst?: boolean; empty?: string } = $props();

  const env = getEnv();
  const r = $derived(refs ?? env.refs);
  const shown = $derived(sorted ? newestFirst(traces) : traces);
  let open = $state<Record<string, boolean>>({});
  // svelte-ignore state_referenced_locally
  const firstId = expandFirst && traces[0] ? traces[0].id || traces[0].started_at : undefined;
  const isOpen = (id: string) => open[id] ?? id === firstId;

  const duration = (tr: Trace) => {
    if (!tr.finished_at) return '';
    const ms = new Date(tr.finished_at).getTime() - new Date(tr.started_at).getTime();
    return Number.isFinite(ms) ? (ms < 1000 ? `${Math.max(0, ms)} ms` : `${(ms / 1000).toFixed(1)} s`) : '';
  };
  const steps = (tr: Trace): TraceStep[] => (Array.isArray(tr.steps) ? tr.steps : []);
  const value = (v: unknown) => (typeof v === 'object' && v !== null ? JSON.stringify(v) : String(v));
  const stepCap = (s: TraceStep) => (s.capability_id ? (r.cap(s.capability_id)?.label ?? s.capability_id) : '');
</script>

{#if shown.length === 0}
  <p class="meta">{empty || t('automations.trace.none')}</p>
{:else}
  <ol class="traces">
    {#each shown as tr (tr.id || tr.started_at)}
      {@const id = tr.id || tr.started_at}
      <li class="run" data-testid="trace">
        <button type="button" class="head" aria-expanded={isOpen(id)} onclick={() => (open[id] = !isOpen(id))}>
          <span class="caret" aria-hidden="true">{isOpen(id) ? '▾' : '▸'}</span>
          <time datetime={tr.started_at}>{formatDate(new Date(tr.started_at), { dateStyle: 'short', timeStyle: 'medium' })}</time>
          <span class="ae-badge ae-{resultTone(tr.result)}" data-result={tr.result}>{resultLabel(tr.result)}</span>
          <span class="trigger">{describeTraceTrigger(r, tr.trigger)}</span>
          {#if duration(tr)}<span class="meta">{duration(tr)}</span>{/if}
        </button>
        {#if isOpen(id)}
          <div class="body">
            {#if tr.error}
              {@const err = splitTraceError(tr.error)}
              <p class="error" data-testid="trace-error">
                {reasonLabel(err.reason)}
                {#if err.path}<span class="path ae-code">{err.path}</span>{/if}
                {#if err.detail}<span class="meta">{err.detail}</span>{/if}
              </p>
            {/if}
            {#if steps(tr).length === 0}
              <p class="meta">{t('automations.trace.no_steps')}</p>
            {:else}
              <ul class="steps">
                {#each steps(tr) as s, i (i)}
                  <li data-testid="step">
                    <span class="path ae-code">{s.path}</span>
                    <span class="what">
                      <strong>{stepTypeLabel(s.type)}</strong>
                      {#if stepCap(s)} {stepCap(s)}{/if}
                      {#if s.command} · {s.command}{/if}
                      {#if s.value !== undefined && s.value !== null} · <span class="ae-code">{value(s.value)}</span>{/if}
                    </span>
                    <span class="ae-badge ae-{resultTone(s.result)}" data-result={s.result}>{stepResultLabel(s.result)}</span>
                    {#if s.pending}<span class="meta">{t('automations.trace.pending')}</span>{/if}
                    {#if s.reason}<span class="meta">{reasonLabel(s.reason)}</span>{/if}
                    {#if s.error}<span class="error">{s.error}</span>{/if}
                    {#if s.skipped?.length}
                      <span class="meta">{t('automations.trace.skipped', { names: s.skipped.join(', ') })}{s.skipped_hidden ? ` +${s.skipped_hidden}` : ''}</span>
                    {/if}
                  </li>
                {/each}
              </ul>
            {/if}
          </div>
        {/if}
      </li>
    {/each}
  </ol>
{/if}

<style>
  .traces {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  .run {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    width: 100%;
    text-align: left;
    background: none;
    color: var(--color-text);
    font-weight: 500;
    padding: var(--space-2) var(--space-3);
  }
  .trigger {
    flex: 1 1 12rem;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .body {
    border-top: 1px solid var(--color-border);
    padding: var(--space-2) var(--space-3);
  }
  .steps {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  .steps li {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-2);
    align-items: baseline;
  }
  .path {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .what {
    overflow-wrap: anywhere;
  }
</style>
