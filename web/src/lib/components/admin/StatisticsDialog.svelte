<script lang="ts">
  import type { AdminCapability } from '$lib/admin/types';
  import { formatDuration } from '$lib/automations';
  import Dialog from '$lib/components/Dialog.svelte';
  import StatChart from '$lib/components/StatChart.svelte';
  import { errorMessage } from '$lib/errors';
  import { formatDate, formatNumber, t } from '$lib/i18n';
  import { consumption, loadStatistics, METER_UNITS, STAT_RANGES, type StatPeriod, type StatRange } from '$lib/statistics';

  /**
   * Long-term statistics of a capability (like Home Assistant's): minimum,
   * mean and maximum of a numeric value, on-time and switch-ons of an on/off
   * value, per hour, day or month. Newest first.
   */
  let { cap, unit = '', onclose }: { cap: AdminCapability; unit?: string; onclose: () => void } = $props();

  let range = $state<StatRange>('day');
  let rows = $state<StatPeriod[]>([]);
  let loading = $state(true);
  let error = $state('');

  // Only the answer for the range chosen last counts (a slower earlier one
  // must not overwrite it).
  let seq = 0;
  $effect(() => {
    const r = range;
    const mine = ++seq;
    loading = true;
    loadStatistics(cap.id, r).then(
      (list) => {
        if (mine === seq) (rows = [...list].reverse()), (error = ''), (loading = false);
      },
      (e) => {
        if (mine === seq) (error = errorMessage(e)), (loading = false);
      }
    );
  });

  const numeric = $derived(rows.some((r) => r.min !== null));
  // A counter (kWh, m³ …): its use per period is what matters.
  const meter = $derived(numeric && METER_UNITS.has(unit));
  const onOff = $derived(rows.some((r) => r.on_seconds !== null));
  // Values on the axis and in hover texts keep their unit.
  const num = (v: number | null) => (v === null ? '–' : `${formatNumber(v, { maximumFractionDigits: 1 })}${unit ? ` ${unit}` : ''}`);
  const when = (s: string) => {
    const d = new Date(s);
    switch (STAT_RANGES[range].period) {
      case 'hour':
        return formatDate(d, { weekday: 'short', hour: '2-digit', minute: '2-digit' });
      case 'month':
        return formatDate(d, { month: 'long', year: 'numeric' });
      default:
        return formatDate(d, { weekday: 'short', day: 'numeric', month: 'short' });
    }
  };
</script>

<Dialog title={t('admin.statistics.title', { name: cap.name })} oncancel={onclose}>
  <div class="ranges" role="group" aria-label={t('admin.statistics.range')}>
    {#each Object.keys(STAT_RANGES) as r (r)}
      <button type="button" class:secondary={range !== r} aria-pressed={range === r} onclick={() => (range = r as StatRange)}>{t(`admin.statistics.ranges.${r}`)}</button>
    {/each}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}
    <p class="meta">{t('common.loading')}</p>
  {:else if rows.length === 0}
    <p class="meta">{t('admin.statistics.none')}</p>
  {:else}
    {@const chrono = [...rows].reverse()}
    {#if meter}<StatChart rows={chrono} kind="meter" label={(r) => when(r.start)} value={num} />
    {:else if numeric}<StatChart rows={chrono} kind="numeric" label={(r) => when(r.start)} value={num} />{/if}
    {#if onOff}<StatChart rows={chrono} kind="onoff" label={(r) => when(r.start)} value={(v) => formatDuration(v)} axis={(v) => `${formatNumber(v / 3600, { maximumFractionDigits: 1 })} h`} />{/if}
    <div class="table-wrap">
      <table>
        <caption class="sr-only">{t('admin.statistics.title', { name: cap.name })}</caption>
        <thead>
          <tr>
            <th scope="col">{t('admin.statistics.period')}</th>
            {#if meter}<th scope="col">{t('admin.statistics.use')}</th>{/if}
            {#if numeric}
              <th scope="col">{t('admin.statistics.min')}</th>
              <th scope="col">{t('admin.statistics.mean')}</th>
              <th scope="col">{t('admin.statistics.max')}</th>
            {/if}
            {#if onOff}
              <th scope="col">{t('admin.statistics.on_time')}</th>
              <th scope="col">{t('admin.statistics.on_count')}</th>
            {/if}
          </tr>
        </thead>
        <tbody>
          {#each rows as r (r.start)}
            <tr>
              <td>{when(r.start)}</td>
              {#if meter}<td>{num(consumption(r))}</td>{/if}
              {#if numeric}<td>{num(r.min)}</td><td>{num(r.mean)}</td><td>{num(r.max)}</td>{/if}
              {#if onOff}<td>{r.on_seconds === null ? '–' : formatDuration(r.on_seconds)}</td><td>{r.on_count ?? '–'}</td>{/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  <p class="meta">{t('admin.statistics.hint')}</p>
  <div class="actions"><button type="button" class="secondary" onclick={onclose}>{t('common.close')}</button></div>
</Dialog>

<style>
  .ranges {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-bottom: var(--space-3);
  }
  .table-wrap {
    overflow-x: auto;
    max-height: 24rem;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th,
  td {
    text-align: left;
    padding: var(--space-1) var(--space-2);
    border-bottom: 1px solid var(--color-border);
    white-space: nowrap;
  }
</style>
