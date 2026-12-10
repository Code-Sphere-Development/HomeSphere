<script lang="ts">
  import type { Device } from '$lib/devices';
  import { groupProblems, type HealthReport } from '$lib/health';
  import { formatDate, t } from '$lib/i18n';

  /** Health summary or problem list (dashboard "Wartung/Health"). */
  let { kind, report, devices }: { kind: 'summary' | 'list'; report: HealthReport; devices: Device[] } = $props();

  const groups = $derived(groupProblems(report.problems));
  const deviceName = (id?: string) => devices.find((d) => d.id === id)?.name ?? '';
  const label = (prefix: string, key: string) => {
    const k = `${prefix}.${key}`;
    const s = t(k);
    return s === k ? key : s;
  };
</script>

{#if kind === 'summary'}
  <p class="summary" data-status={report.status}>
    <strong>{label('health.status', report.status)}</strong>
    — {t('health.problem_count', { count: groups.length })}
    {#if report.checked_at}<span class="meta">({t('health.checked_at', { time: formatDate(new Date(report.checked_at)) })})</span>{/if}
  </p>
{:else if groups.length === 0}
  <p class="meta">{t('health.no_problems')}</p>
{:else}
  <ul class="problems">
    {#each groups as p, i (i)}
      <li data-severity={p.severity}>
        <strong>{label('health.severity', p.severity)}:</strong>
        {label('health.kinds', p.kind)}
        {#if deviceName(p.device_id)}– {deviceName(p.device_id)}{/if}
        {#if p.plugin_id}– {p.plugin_id}{/if}
        {#if p.count > 1}– {t('health.grouped_values', { count: p.count })}{/if}
        <span class="meta">({t('health.since', { time: formatDate(new Date(p.since)) })})</span>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .summary {
    margin: 0;
  }
  .problems {
    margin: 0;
    padding-left: 1.2rem;
    display: grid;
    gap: 0.3rem;
  }
</style>
