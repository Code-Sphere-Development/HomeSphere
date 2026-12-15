<script lang="ts">
  import { mdiWaterPercent, mdiWeatherWindy } from '@mdi/js';
  import { onMount } from 'svelte';
  import { currentState } from '$lib/devices';
  import Icon from '$lib/components/Icon.svelte';
  import { formatDate, formatNumber } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { now } from '$lib/calendar/store.svelte';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { fitRows } from '../fit-rows';
  import { localDay, pickWeather, upcomingDays, upcomingHours, weatherView } from '../home-data';
  import { weatherIcon } from '../weather-icons';

  /**
   * `weather` (Wetter): the weather contract of a weather plugin (a
   * capability with attributes.weather_contract 1): current conditions
   * (symbol, temperature, feels like, humidity, wind), the next `days` days
   * (default 5, 1–7: weekday, symbol, high/low, chance of rain) and, with
   * `show_hourly`, the next hours of today. `capability_id` picks the
   * capability (none: the first one). The plugin's attribution is shown small.
   * The day rows form a compact grid (day, symbol, chance of rain, high/low)
   * of limited width (two columns on a wide tile); only whole rows show, as
   * many as fit (`days` is the upper limit), with "+N weitere" below.
   */
  let { config, host }: WidgetProps = $props();

  const days = $derived(Number.isInteger(config.days) && (config.days as number) >= 1 ? Math.min(7, config.days as number) : 5);
  const source = $derived(pickWeather($deviceSource.devices, config.capability_id));
  const view = $derived(source ? weatherView(source.cap, currentState(source.cap, $states.get(source.cap.id)), host.locale, host.t) : null);
  const at = $derived(new Date($now));
  const daily = $derived(view ? upcomingDays(view.daily, at, days) : []);
  const hourly = $derived(view && config.show_hourly === true ? upcomingHours(view.hourly, at, 12) : []);

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(source ? [source.cap.id] : []));
  onMount(() => () => watcher.stop());

  const deg = (v: number | null) => (v === null ? '–' : `${formatNumber(Math.round(v))}°`);
  const pct = (v: number | null) => (v === null ? '' : `${formatNumber(Math.round(v))} %`);
  const dayLabel = (date: string) => {
    const today = localDay(at);
    if (date === today) return host.t('calendar.chip.today');
    const tomorrow = new Date(at);
    tomorrow.setDate(tomorrow.getDate() + 1);
    if (date === localDay(tomorrow)) return host.t('widgets.weather.tomorrow');
    const [y, m, d] = date.split('-').map(Number);
    return formatDate(new Date(y, m - 1, d, 12), { weekday: 'short' });
  };
</script>

<div class="weather" use:fitRows={{ text: (n) => host.t('widgets.more_rows', { n }), rows: '.days li' }}>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if !source || !view}
    <p class="meta" role="status">{host.t('widgets.weather.none')}</p>
  {:else}
    <header class="now">
      <Icon path={weatherIcon(view.condition, view.isDay)} size="3.5rem" label={view.conditionLabel} />
      <div class="main">
        <span class="temp">{view.temperature === null ? '–' : `${formatNumber(view.temperature, { maximumFractionDigits: 1 })} °C`}</span>
        <span class="cond">{[view.conditionLabel, view.location].filter(Boolean).join(' · ')}</span>
      </div>
      <dl class="facts">
        {#if view.apparent !== null}
          <div><dt>{host.t('widgets.weather.feels_like')}</dt><dd>{formatNumber(view.apparent, { maximumFractionDigits: 1 })} °C</dd></div>
        {/if}
        {#if view.humidity !== null}
          <div><dt><Icon path={mdiWaterPercent} size="1em" label={host.t('widgets.weather.humidity')} /></dt><dd>{pct(view.humidity)}</dd></div>
        {/if}
        {#if view.wind !== null}
          <div><dt><Icon path={mdiWeatherWindy} size="1em" label={host.t('widgets.weather.wind')} /></dt><dd>{formatNumber(Math.round(view.wind))} km/h</dd></div>
        {/if}
      </dl>
    </header>

    {#if hourly.length > 0}
      <ul class="hours" aria-label={host.t('widgets.weather.hourly')}>
        {#each hourly as h (h.time)}
          <li>
            <span class="h">{formatDate(h.hour, { hour: '2-digit', minute: undefined })}</span>
            <Icon path={weatherIcon(h.condition, h.isDay)} size="1.5rem" />
            <span class="t">{deg(h.temperature)}</span>
            {#if h.rain !== null && h.rain > 0}<span class="rain">{pct(h.rain)}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}

    {#if daily.length > 0}
      <ul class="days" aria-label={host.t('widgets.weather.daily')}>
        {#each daily as d (d.date)}
          <li>
            <span class="day">{dayLabel(d.date)}</span>
            <Icon path={weatherIcon(d.condition)} size="1.5rem" label={host.t(`widgets.weather.conditions.${d.condition}`)} />
            <span class="rain">{#if d.rain !== null}{pct(d.rain)}{/if}</span>
            <span class="range"><strong>{deg(d.max)}</strong> <span class="low">{deg(d.min)}</span></span>
          </li>
        {/each}
      </ul>
    {/if}

    {#if view.attribution}<p class="attr">{view.attribution}</p>{/if}
  {/if}
</div>

<style>
  .weather {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 0;
    /* the "+N weitere" line is spaced by the gap, not by a margin on top of it */
    --more-rows-gap: 0px;
  }
  .weather > p {
    margin: 0;
  }
  .now {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
  }
  .main {
    display: grid;
    flex: 1 1 6rem;
    min-width: 0;
  }
  .temp {
    font-size: var(--font-size-xl, 2rem);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .cond,
  .low,
  .attr,
  dt {
    color: var(--color-text-muted);
  }
  .facts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin: 0 0 0 auto;
  }
  .facts div {
    display: flex;
    align-items: center;
    gap: var(--space-1);
  }
  dd {
    margin: 0;
    font-variant-numeric: tabular-nums;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .hours {
    display: flex;
    gap: var(--space-3);
    overflow-x: auto;
    padding-bottom: var(--space-1);
  }
  .hours li {
    display: grid;
    justify-items: center;
    gap: 0.125rem;
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
  }
  .rain {
    color: var(--color-accent);
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
  }
  /* Compact rows of limited width: the temperatures stay near the day instead of far right. */
  .days {
    display: grid;
    gap: 2px;
    max-width: 26rem;
  }
  .days li {
    display: grid;
    grid-template-columns: minmax(3rem, 5.5rem) 1.5rem 3.25rem minmax(4rem, 1fr);
    align-items: center;
    gap: var(--space-3);
  }
  @container tile (min-width: 36rem) {
    .days {
      max-width: none;
      grid-template-columns: repeat(2, minmax(0, 24rem));
      column-gap: var(--space-6, 2rem);
    }
  }
  .range {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .attr {
    order: 2;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex: none;
    font-size: var(--font-size-xs, 0.75rem);
    line-height: 1.2;
  }
  .cond {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .days li > :first-child {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* Wide enough: the facts stand as a column beside the temperature instead of a line of their own. */
  @container tile (min-width: 21rem) {
    .facts {
      flex-direction: column;
      flex-wrap: nowrap;
      align-items: flex-end;
      gap: 0;
      font-size: var(--font-size-s);
    }
  }
  @container tile (max-width: 19rem) {
    .days li {
      grid-template-columns: minmax(0, 1fr) 1.5rem auto;
    }
    .days .rain {
      display: none;
    }
    .facts {
      flex-basis: 100%;
      margin-left: 0;
    }
  }
  @container tile (max-width: 14rem) {
    .now :global(svg) {
      width: 2.5rem;
      height: 2.5rem;
    }
    .facts {
      display: none;
    }
    .attr {
      display: none;
    }
  }
  /* One row high: current conditions only. */
  @container tile (max-height: 6.5rem) {
    .hours,
    .days,
    .attr,
    .facts {
      display: none;
    }
    .now {
      flex-wrap: nowrap;
      height: 100%;
      gap: var(--space-2);
    }
    .now :global(svg) {
      flex: none;
      width: 2.5rem;
      height: 2.5rem;
    }
    .temp {
      font-size: var(--font-size-l);
    }
  }
  @container tile (max-height: 6.5rem) and (max-width: 8rem) {
    .weather {
      padding: var(--space-2);
    }
    .now {
      flex-direction: column;
      align-items: flex-start;
      justify-content: center;
      gap: 0;
    }
    .now :global(svg) {
      width: 1.75rem;
      height: 1.75rem;
    }
    .temp {
      font-size: var(--font-size-m);
    }
    .cond {
      display: none;
    }
  }
  /* Not tall enough for the forecast to be useful beside the hours: fewer rows. */
  @container tile (max-height: 12rem) {
    .hours {
      display: none;
    }
  }
</style>
