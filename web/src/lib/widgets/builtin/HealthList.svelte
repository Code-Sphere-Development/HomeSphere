<script lang="ts">
  import HealthWidget from '$lib/components/HealthWidget.svelte';
  import type { WidgetProps } from '../contract';
  import { healthSource } from '../health-source';

  /**
   * `health_list`: status, count and the problems of the core in one tile
   * (data from the health source, not from a capability).
   */
  let { host }: WidgetProps = $props();
</script>

{#if $healthSource.report}
  <div class="health">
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
</style>
