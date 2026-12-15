<script lang="ts">
  import HealthWidget from '$lib/components/HealthWidget.svelte';
  import type { WidgetProps } from '../contract';
  import { fitRows } from '../fit-rows';
  import { healthSource } from '../health-source';

  /**
   * `health_list`: status, count and the problems of the core in one tile
   * (data from the health source, not from a capability). Only whole
   * problems are shown, the rest as "+N weitere" (fitRows), as in the other lists.
   */
  let { host }: WidgetProps = $props();
</script>

{#if $healthSource.report}
  <div class="health" use:fitRows={(n) => host.t('widgets.more_rows', { n })}>
    <HealthWidget kind="summary" report={$healthSource.report} devices={$healthSource.devices} />
    <HealthWidget kind="list" report={$healthSource.report} devices={$healthSource.devices} />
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
  .health :global(.summary) {
    overflow-wrap: anywhere;
  }
  @container tile (max-width: 8rem) {
    .health {
      padding: var(--space-2);
    }
    .health :global(.meta) {
      display: none;
    }
  }
  /* One row high: the status only. */
  @container tile (max-height: 6.5rem) {
    .health {
      display: flex;
      align-items: center;
      overflow: hidden;
    }
    .health > :global(*:nth-child(n + 2)) {
      display: none;
    }
  }
</style>
