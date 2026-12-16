<script lang="ts">
  import { onMount } from 'svelte';
  import { formatEnergy, type EnergyData, formatPower, powerCapabilities, powerRows, totalWatts } from '$lib/energy';
  import { compareChange, costOf, formatMoney, formatPrice, priceOf, type Change } from '$lib/energy-model';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { energyFor, energySource, powerTrend } from '../energy-source';

  /**
   * `energy_stats` ("Energie-Kennzahlen"): up to four cards: the power right
   * now with the last hour as a small curve, today and the last 7 days with
   * the change against the same stretch before (finished hours only), and
   * today's cost when an electricity price is set (Verwaltung > Einstellungen).
   * Cards that have no data (no power sensors, no energy counters, no price)
   * are left out. No comparison is shown when nothing earlier was recorded.
   */
  let { host }: WidgetProps = $props();

  const watcher = createCapabilityWatcher();
  const ids = $derived(powerCapabilities($energySource.devices).map((p) => p.cap.id));
  $effect(() => watcher.set(ids));
  onMount(() => () => watcher.stop());

  const hasPower = $derived(ids.length > 0);
  const total = $derived(totalWatts(powerRows($energySource.devices, (id) => $states.get(id))));
  const day = energyFor('day');
  const week = energyFor('week');
  const dayData = $derived($day.status === 'ready' ? $day.data : null);
  const weekData = $derived($week.status === 'ready' ? $week.data : null);
  const hasMeter = $derived((dayData?.meters ?? weekData?.meters ?? 0) > 0);
  const price = $derived(priceOf(dayData ?? weekData));
  const showCost = $derived(hasMeter && price !== null && dayData !== null);
  // The month-to-date figure is only fetched while a price is set.
  let monthData = $state<EnergyData | null>(null);
  $effect(() => {
    if (price === null) {
      monthData = null;
      return;
    }
    return energyFor('mtd').subscribe((s) => (monthData = s.status === 'ready' ? s.data : null));
  });

  const trend = $derived($powerTrend.status === 'ready' ? $powerTrend.data : null);
  const spark = $derived.by(() => {
    const pts = trend?.points ?? [];
    if (pts.length < 2) return '';
    const max = Math.max(1, ...pts.map((p) => p.watts), total ?? 0);
    return pts.map((p, i) => `${((i / (pts.length - 1)) * 200).toFixed(1)},${(34 - (p.watts / max) * 30).toFixed(1)}`).join(' ');
  });
  const peak = $derived(Math.max(trend?.peak ?? 0, total ?? 0));

  /** "1,91 kWh" → ["1,91", "kWh"] (the unit is set smaller). */
  const split = (s: string): [string, string] => {
    const i = s.lastIndexOf(' ');
    return i < 0 ? [s, ''] : [s.slice(0, i), s.slice(i + 1)];
  };
  const changeText = (c: Change) => (c.dir === 'same' ? host.t('widgets.energy.stats.same') : `${c.dir === 'up' ? '▲' : '▼'} ${c.pct} % ${host.t(`widgets.energy.stats.${c.dir === 'up' ? 'up' : 'down'}`)}`);
  const dayChange = $derived(compareChange(dayData?.compare));
  const weekChange = $derived(compareChange(weekData?.compare));
  const todayCost = $derived(dayData && price !== null ? costOf(dayData.kwh, price) : null);
  const monthCost = $derived(monthData && price !== null ? costOf(monthData.kwh, price) : null);
  const failed = $derived($day.status === 'failed' && $week.status === 'failed');
  const cards = $derived((hasPower ? 1 : 0) + (hasMeter ? 2 : 0) + (showCost ? 1 : 0));
</script>

<div class="stats" role="group" aria-label={host.t('widgets.energy.stats_title')} data-cards={cards}>
  {#if hasPower}
    <section class="card">
      <h3>{host.t('widgets.energy.stats.now')}</h3>
      {#if total !== null}
        {@const [num, unit] = split(formatPower(total))}
        <p class="big">{num} <small>{unit}</small></p>
      {:else}
        <p class="big">–</p>
      {/if}
      {#if spark}
        <svg class="spark" viewBox="0 0 200 36" preserveAspectRatio="none" aria-hidden="true"><polyline points={spark} vector-effect="non-scaling-stroke" /></svg>
      {/if}
      <p class="meta">{host.t('widgets.energy.stats.last_hour')}{#if peak > 0}{' · '}{host.t('widgets.energy.stats.peak', { value: formatPower(peak) })}{/if}</p>
    </section>
  {/if}
  {#if hasMeter && dayData}
    {@const [num, unit] = split(formatEnergy(dayData.kwh))}
    <section class="card">
      <h3>{host.t('widgets.energy.stats.today')}</h3>
      <p class="big">{num} <small>{unit}</small></p>
      {#if dayChange}
        <p class="meta"><span class="chg {dayChange.dir}">{changeText(dayChange)}</span> {host.t('widgets.energy.stats.vs_day')}</p>
      {/if}
    </section>
  {/if}
  {#if hasMeter && weekData}
    {@const [num, unit] = split(formatEnergy(weekData.kwh))}
    <section class="card">
      <h3>{host.t('widgets.energy.stats.week')}</h3>
      <p class="big">{num} <small>{unit}</small></p>
      {#if weekChange}
        <p class="meta"><span class="chg {weekChange.dir}">{changeText(weekChange)}</span> {host.t('widgets.energy.stats.vs_week')}</p>
      {/if}
    </section>
  {/if}
  {#if showCost && todayCost !== null && price !== null}
    <section class="card" title={host.t('widgets.energy.stats.cost_hint')}>
      <h3>{host.t('widgets.energy.stats.cost')}</h3>
      <p class="big">{formatMoney(todayCost)}</p>
      <p class="meta">
        {host.t('widgets.energy.stats.cost_at', { price: formatPrice(price) })}{#if monthCost !== null}{' · '}{host.t('widgets.energy.stats.cost_month', { cost: formatMoney(monthCost) })}{/if}
      </p>
    </section>
  {/if}
  {#if cards === 0}
    <p class="meta" role="status">{failed ? host.t('widgets.energy.failed') : host.t('widgets.graph.loading')}</p>
  {/if}
</div>

<style>
  .stats {
    height: 100%;
    box-sizing: border-box;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(9.5rem, 1fr));
    grid-auto-rows: minmax(0, 1fr);
    gap: var(--space-2);
    min-width: 0;
    overflow: auto;
  }
  .card {
    min-width: 0;
    box-sizing: border-box;
    display: flex;
    flex-direction: column;
    justify-content: flex-start;
    gap: var(--space-1);
    padding: var(--space-3);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-l);
    overflow: hidden;
  }
  h3 {
    margin: 0;
    font-size: var(--font-size-s);
    font-weight: 500;
    color: var(--color-text-muted);
  }
  .big {
    flex: none;
    margin: 0;
    font-size: var(--font-size-xl, 1.5rem);
    font-weight: 700;
    line-height: 1.1;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .big small {
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  .meta {
    margin: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  .chg {
    font-weight: 600;
  }
  .chg.up {
    color: var(--color-warn);
  }
  .chg.down {
    color: var(--color-ok);
  }
  /* Two columns where the widget is narrow; an odd last card takes the full width. */
  @container tile (max-width: 30rem) {
    .stats {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .card:last-child:nth-child(odd) {
      grid-column: 1 / -1;
    }
  }
  .spark {
    width: 100%;
    height: 1.75rem;
    flex: none;
  }
  .spark polyline {
    fill: none;
    stroke: var(--color-accent);
    stroke-width: 2;
    stroke-linejoin: round;
    stroke-linecap: round;
  }
</style>
