<script lang="ts">
  import HealthWidget from '$lib/components/HealthWidget.svelte';
  import { batteryRows } from '$lib/battery';
  import { formatDate } from '$lib/i18n';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { healthSource } from '../health-source';

  /**
   * `health_list`: status, count and the problems of the core in one tile,
   * then the battery levels of all devices (data from the health source,
   * not from a capability).
   */
  let { host }: WidgetProps = $props();

  const batteries = $derived(batteryRows($healthSource.devices, (id) => $states.get(id)));
</script>

{#if $healthSource.report}
  <div class="health">
    <HealthWidget kind="summary" report={$healthSource.report} devices={$healthSource.devices} />
    <HealthWidget kind="list" report={$healthSource.report} devices={$healthSource.devices} />
    {#if batteries.length > 0}
      <h3>{host.t('health.batteries')}</h3>
      <ul class="batteries">
        {#each batteries as b (b.deviceId + b.name)}
          <li data-level={b.level}>
            <span>{b.name}</span>
            <span class="bar" aria-hidden="true"><span style:width="{b.percent ?? 0}%"></span></span>
            <span class="pct">{b.percent === null ? '–' : `${Math.round(b.percent)} %`}</span>
            {#if b.reportedAt}<span class="meta">{formatDate(new Date(b.reportedAt))}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  </div>
{:else if $healthSource.failed}
  <p class="health meta" role="status">{host.t('widgets.health.unavailable')}</p>
{/if}

<style>
  .health {
    margin: 0;
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
  }
  h3 {
    font-size: var(--font-size-m);
    margin: var(--space-4) 0 var(--space-2);
  }
  .batteries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .batteries li {
    display: grid;
    grid-template-columns: minmax(8rem, 1fr) minmax(4rem, 10rem) 3.5rem auto;
    align-items: center;
    gap: var(--space-3);
  }
  .bar {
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
  li[data-level='warning'] .bar span {
    background: var(--color-warn);
  }
  li[data-level='problem'] .bar span {
    background: var(--color-problem);
  }
  li[data-level='warning'] .pct,
  li[data-level='problem'] .pct {
    font-weight: 600;
    color: var(--color-problem);
  }
  .pct {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
</style>
