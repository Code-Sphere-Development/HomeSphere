<script lang="ts">
  import type { Device } from '$lib/devices';
  import { affectedDevices, problemRows, type HealthReport } from '$lib/health';
  import ProblemList from './ProblemList.svelte';
  import { formatDate, t } from '$lib/i18n';
  import { displayName } from '$lib/text';

  /** Health summary or problem list (dashboard "Wartung/Health"). */
  let { kind, report, devices }: { kind: 'summary' | 'list'; report: HealthReport; devices: Device[] } = $props();

  // As many as the list has rows (a device with two unreachable values is one problem).
  const total = $derived(problemRows(report.problems));
  const nDevices = $derived(affectedDevices(report.problems));
  const counted = $derived(
    [total === 1 ? t('health.problem_count_one') : t('health.problem_count', { count: total }), nDevices === 1 ? t('health.on_devices_one') : nDevices > 1 ? t('health.on_devices', { devices: nDevices }) : ''].filter(Boolean).join(' ')
  );
  const capName = (id?: string) => devices.flatMap((d) => d.capabilities).find((c) => c.id === id)?.name || id || '';
  const deviceName = (id?: string) => displayName(devices.find((d) => d.id === id)?.name);
  const label = (prefix: string, key: string) => {
    const k = `${prefix}.${key}`;
    const s = t(k);
    return s === k ? key : s;
  };
</script>

{#if kind === 'summary'}
  <p class="summary" data-status={report.status}>
    <strong>{label('health.status', report.status)}</strong>
    — {counted}
    {#if report.checked_at}<span class="meta">({t('health.checked_at', { time: formatDate(new Date(report.checked_at)) })})</span>{/if}
  </p>
{:else}
  <ProblemList problems={report.problems} {deviceName} {capName} />
{/if}

<style>
  .summary {
    margin: 0;
  }
</style>
