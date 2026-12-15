<script lang="ts">
  import { label } from '$lib/admin/format';
  import { problemDetail, problemKey, problemSubject, type Problem } from '$lib/admin/health';
  import { compareProblems, groupProblems, type HealthProblem } from '$lib/health';
  import { problemAction } from '$lib/healthKinds';
  import { formatDate, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import ProblemMembers from './ProblemMembers.svelte';

  /**
   * The list of health problems (dashboard widget and Verwaltung › Systemzustand):
   * one row per report with a severity badge (text, not only colour), the title,
   * a sentence of explanation, "seit …" and, for administrators, a link to the
   * page where it is fixed. Problems come before warnings, the oldest first.
   * Links only: nothing on this list controls anything.
   */
  let {
    problems,
    deviceName,
    pluginName = (id: string) => id,
    capName
  }: {
    problems: HealthProblem[];
    deviceName: (id?: string) => string;
    pluginName?: (id: string) => string;
    capName: (id?: string) => string;
  } = $props();

  /** Unique per list instance (the same list can be on a dashboard twice). */
  const uid = $props.id();
  const groups = $derived(groupProblems(problems).sort(compareProblems));
  const isAdmin = $derived($app.me?.is_admin === true && $app.me?.client?.kiosk !== true);
  const asProblem = (p: HealthProblem): Problem => ({ ...p, detail: p.detail ?? undefined });
  const subject = (p: HealthProblem) => problemSubject(asProblem(p), deviceName, pluginName);
  const detail = (p: HealthProblem) => problemDetail(asProblem(p), t, pluginName);
  /** The explanation of a kind; none for a kind this version does not know. */
  const explanation = (kind: string) => {
    const k = `health.explain.${kind}`;
    const s = t(k);
    return s === k ? '' : s;
  };
  const action = (p: HealthProblem) => (isAdmin ? problemAction(p, { userId: $app.me?.id }) : null);
</script>

{#if groups.length === 0}
  <p class="meta">{t('health.no_problems')}</p>
{:else}
  <ul class="problems">
    {#each groups as p, i (problemKey(p))}
      {@const go = action(p)}
      {@const what = [subject(p), explanation(p.kind), detail(p)].filter(Boolean)}
      <li data-severity={p.severity}>
        <span class="sev" data-severity={p.severity}>{label('health.severity', p.severity)}</span>
        <div class="body">
          <strong>{label('health.kinds', p.kind)}</strong>
          {#if what.length > 0}<div class="what">{what.join(' · ')}</div>{/if}
          {#if p.count > 1}<div class="what"><ProblemMembers members={p.members} name={capName} id={`${uid}-pm-${i}`} /></div>{/if}
          <div class="meta">{t('health.since', { time: formatDate(new Date(p.since)) })}</div>
        </div>
        {#if go}<a class="fix" href={go.href}>{t(`health.action.${go.action}`)}</a>{/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .problems {
    margin: 0;
    padding: 0;
    list-style: none;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: var(--space-3);
    padding: var(--space-3);
  }
  li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  .sev {
    flex: none;
    padding: 0.1rem var(--space-2);
    border-radius: 999px;
    border: 1px solid currentColor;
    font-size: var(--font-size-s, 0.85rem);
    font-weight: 700;
  }
  .sev[data-severity='problem'] {
    color: var(--color-problem);
    background: color-mix(in srgb, var(--color-problem) 12%, transparent);
  }
  .sev[data-severity='warning'] {
    color: var(--color-warn);
    background: color-mix(in srgb, var(--color-warn) 12%, transparent);
  }
  .body {
    flex: 1 1 12rem;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .what {
    color: var(--color-text-muted);
    font-size: var(--font-size-s, 0.9rem);
  }
  .fix {
    flex: none;
    display: inline-flex;
    align-items: center;
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
    font-weight: 600;
    text-decoration: none;
  }
</style>
