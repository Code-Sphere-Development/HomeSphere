<script lang="ts">
  import { energyRange, formatEnergy, topDevices } from '$lib/energy';
  import { formatNumber } from '$lib/i18n';
  import type { WidgetProps } from '../contract';
  import { entryName, shows } from '../display';
  import { energyData } from '../energy-source';
  import EnergyRanges from './EnergyRanges.svelte';

  /** How many devices get a row of their own; the rest is "Sonstige". */
  const TOP = 8;

  /**
   * `energy_by_device` ("Verbrauch nach Gerät"): the consumption of the
   * selected period per device, highest first, with the top devices and the
   * rest as "Sonstige", each with its share as a bar. Same data and period
   * switch as the consumption chart. Display: `show_share` (the share column
   * with its bar), `labels` per device (see ../display).
   */
  let { config, host }: WidgetProps = $props();

  const state = $derived($energyData);
  const data = $derived(state.status === 'ready' ? state.data : null);
  const rows = $derived(data ? topDevices(data.devices, TOP, host.t('widgets.energy.other')) : []);
  const showShare = $derived(shows(config, 'show_share'));
  const percent = (share: number) => `${formatNumber(Math.round(share * 100))} %`;
</script>

<div class="by-device">
  <div class="head">
    <strong>{host.t('widgets.energy.by_device_title')}</strong>
    <span class="rng"><EnergyRanges {host} /></span>
  </div>
  {#if data && rows.length > 0}
    <table>
      <caption class="sr-only">{host.t('widgets.energy.by_device_title')}, {host.t(`widgets.energy.ranges.${$energyRange}`)}</caption>
      <thead>
        <tr>
          <th scope="col">{host.t('widgets.energy.device')}</th>
          <th scope="col" class="num">{host.t('widgets.energy.consumption')}</th>
          {#if showShare}<th scope="col" class="share">{host.t('widgets.energy.share')}</th>{/if}
        </tr>
      </thead>
      <tbody>
        {#each rows as r (r.deviceId ?? '\u0000other')}
          <tr class:other={r.deviceId === null}>
            <th scope="row">{r.deviceId === null ? r.name : entryName(config, r.deviceId, r.name)}</th>
            <td class="num">{formatEnergy(r.kwh)}</td>
            {#if showShare}
              <td class="share">
                <div class="cell">
                  <span class="bar" aria-hidden="true"><span style:width="{Math.round(r.share * 100)}%"></span></span>
                  <span class="pct">{percent(r.share)}</span>
                </div>
              </td>
            {/if}
          </tr>
        {/each}
      </tbody>
    </table>
  {:else if data}
    <p class="meta" role="status">{host.t('widgets.energy.by_device_empty')}</p>
  {:else if state.status === 'failed'}
    <p class="meta" role="status">{host.t('widgets.energy.failed')}</p>
  {:else}
    <p class="meta" role="status">{host.t('widgets.graph.loading')}</p>
  {/if}
</div>

<style>
  .by-device {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: var(--space-2);
  }
  .rng {
    flex: 1 1 17rem;
    max-width: 22rem;
    margin-left: auto;
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th,
  td {
    padding: var(--space-1) var(--space-2);
    border-bottom: 1px solid var(--color-border);
    text-align: left;
    font-weight: normal;
  }
  thead th {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  tbody th {
    max-width: 14rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .share {
    min-width: 7rem;
  }
  .cell {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .bar {
    flex: 1;
    height: 0.5rem;
    border-radius: 1rem;
    background: var(--color-surface-sunken);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--color-accent);
  }
  .pct {
    min-width: 3rem;
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .other th {
    font-style: italic;
  }
  .head strong {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  tbody th {
    max-width: 0;
    width: 100%;
  }
  @container tile (max-width: 19rem) {
    .share,
    thead th:nth-child(3) {
      display: none;
    }
  }
  @container tile (max-width: 8rem) {
    .by-device {
      padding: var(--space-2);
    }
    thead {
      display: none;
    }
    tbody tr {
      display: grid;
    }
    th,
    td {
      border-bottom: none;
      padding: 0 var(--space-1);
    }
    td.num {
      text-align: left;
      font-weight: 600;
      grid-row: 1;
    }
    tbody th {
      grid-row: 2;
      font-size: var(--font-size-s);
      width: auto;
      max-width: none;
    }
  }
  @container tile (max-height: 11rem) {
    .rng {
      display: none;
    }
  }
  /* One row high: the biggest consumer only. */
  @container tile (max-height: 6.5rem) {
    thead,
    tbody tr:nth-child(n + 2),
    caption {
      display: none;
    }
    .by-device {
      justify-content: center;
      overflow: hidden;
    }
  }
</style>
