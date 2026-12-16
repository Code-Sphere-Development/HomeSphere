<script lang="ts">
  import { energyRange, formatEnergy } from '$lib/energy';
  import { costOf, formatMoney, formatPrice, formatShare, priceOf, rankRows } from '$lib/energy-model';
  import type { WidgetProps } from '../contract';
  import { entryName, shows } from '../display';
  import { energyData } from '../energy-source';
  import EnergyRanges from './EnergyRanges.svelte';

  /** How many devices stay in view; the rest folds into "n weitere" (a button that opens them). */
  const SHOWN = 4;

  /**
   * `energy_by_device` ("Wer verbraucht am meisten?"): one bar split by
   * device over the whole consumption of the selected period, below it the
   * ranking with colour dot, name, kWh, share and (with a price) cost. From
   * the fifth device on the list folds into "n weitere", which opens it. Same
   * data and period switch as the consumption chart. Display: `show_share`
   * (share and bar), `labels` per device (see ../display).
   */
  let { config, host }: WidgetProps = $props();

  let open = $state(false);
  const load = $derived($energyData);
  const data = $derived(load.status === 'ready' ? load.data : null);
  const price = $derived(priceOf(data));
  const all = $derived(data ? rankRows(data.devices, price) : []);
  const named = (r: (typeof all)[number]) => entryName(config, r.deviceId, r.name);
  const fold = $derived(all.length - SHOWN >= 2 ? SHOWN : all.length); // one device beyond the limit is shown itself
  const visible = $derived(open ? all : all.slice(0, fold));
  const rest = $derived(all.slice(fold));
  const restSum = $derived({ kwh: rest.reduce((a, r) => a + r.kwh, 0), share: rest.reduce((a, r) => a + r.share, 0) });
  const showShare = $derived(shows(config, 'show_share'));
  const barLabel = $derived(all.slice(0, 6).map((r) => `${named(r)} ${formatShare(r.share)}`).join(', '));
</script>

<div class="by-device">
  <div class="head">
    <strong>{host.t('widgets.energy.rank_title')}</strong>
    <span class="rng"><EnergyRanges {host} /></span>
  </div>
  {#if data && all.length > 0}
    {#if showShare}
      <div class="share" role="img" aria-label={`${host.t('widgets.energy.rank_bar')}: ${barLabel}`}>
        {#each all as r (r.deviceId)}
          <i style:width="{r.share * 100}%" style:background={r.color} title={`${named(r)}: ${formatShare(r.share)}`}></i>
        {/each}
      </div>
    {/if}
    <table>
      <caption class="sr-only">{host.t('widgets.energy.rank_title')}, {host.t(`widgets.energy.ranges.${$energyRange}`)}</caption>
      <thead class="sr-only">
        <tr>
          <th scope="col">{host.t('widgets.energy.device')}</th>
          <th scope="col">{host.t('widgets.energy.consumption')}</th>
          {#if showShare}<th scope="col">{host.t('widgets.energy.share')}</th>{/if}
          {#if price !== null}<th scope="col">{host.t('widgets.energy.rank_cost', { price: formatPrice(price) })}</th>{/if}
        </tr>
      </thead>
      <tbody>
        {#each visible as r (r.deviceId)}
          <tr>
            <th scope="row"><i class="dot" style:background={r.color} aria-hidden="true"></i><span class="nm" title={r.name}>{named(r)}</span></th>
            <td class="kwh">{formatEnergy(r.kwh)}</td>
            {#if showShare}<td class="sub">{formatShare(r.share)}</td>{/if}
            {#if price !== null}<td class="sub">{formatMoney(r.cost ?? 0)}</td>{/if}
          </tr>
        {/each}
        {#if rest.length > 0 && !open}
          <tr class="more">
            <th scope="row" colspan="2">
              <button type="button" class="link" aria-expanded="false" onclick={() => (open = true)}>
                <i class="dot grey" aria-hidden="true"></i>{host.t('widgets.energy.rank_more', { n: rest.length })}
              </button>
            </th>
            <td class="kwh">{formatEnergy(restSum.kwh)}</td>
            {#if showShare}<td class="sub">{formatShare(restSum.share)}</td>{/if}
            {#if price !== null}<td class="sub">{formatMoney(costOf(restSum.kwh, price) ?? 0)}</td>{/if}
          </tr>
        {/if}
      </tbody>
    </table>
    {#if open && rest.length > 0}
      <button type="button" class="link less" aria-expanded="true" onclick={() => (open = false)}>{host.t('widgets.energy.rank_less')}</button>
    {/if}
    {#if price !== null}<p class="meta">{host.t('widgets.energy.rank_cost', { price: formatPrice(price) })}</p>{/if}
  {:else if data}
    <p class="meta" role="status">{host.t('widgets.energy.by_device_empty')}</p>
  {:else if load.status === 'failed'}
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
  .head strong {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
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
  .share {
    display: flex;
    gap: 2px;
    height: 0.9rem;
    flex: none;
    border-radius: 0.5rem;
    overflow: hidden;
  }
  .share i {
    display: block;
    min-width: 2px;
    height: 100%;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th,
  td {
    padding: var(--space-2) var(--space-1);
    border-top: 1px solid var(--color-border-subtle);
    text-align: left;
    font-weight: normal;
    vertical-align: middle;
  }
  tbody tr:first-child th,
  tbody tr:first-child td {
    border-top: 0;
  }
  tbody th {
    max-width: 0;
    width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .nm {
    vertical-align: middle;
  }
  .dot {
    display: inline-block;
    width: 0.7rem;
    height: 0.7rem;
    margin-right: var(--space-2);
    border-radius: 3px;
    vertical-align: middle;
  }
  .dot.grey {
    background: var(--color-text-muted);
  }
  .kwh {
    text-align: right;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .sub {
    text-align: right;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .link {
    min-height: 2.75rem;
    padding: 0 var(--space-2);
    background: none;
    border: 0;
    box-shadow: none;
    color: var(--color-accent);
    font: inherit;
    cursor: pointer;
    text-align: left;
  }
  .link:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: -2px;
  }
  .less {
    align-self: flex-start;
  }
  .meta {
    margin: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  /* Narrow: the share and cost columns drop below the name's line by wrapping the row. */
  @container tile (max-width: 19rem) {
    .sub:last-child {
      display: none;
    }
  }
  @container tile (max-width: 8rem) {
    .by-device {
      padding: var(--space-2);
    }
    .sub,
    .share {
      display: none;
    }
  }
  @container tile (max-height: 11rem) {
    .rng {
      display: none;
    }
  }
  /* One row high: the biggest consumer only. */
  @container tile (max-height: 6.5rem) {
    tbody tr:nth-child(n + 2),
    .share,
    .meta {
      display: none;
    }
    .by-device {
      justify-content: center;
      overflow: hidden;
    }
  }
</style>
