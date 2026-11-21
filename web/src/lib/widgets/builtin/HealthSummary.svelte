<script lang="ts">
  import { getDashboardData } from '$lib/components/dashboard/data';
  import HealthWidget from '$lib/components/HealthWidget.svelte';
  import type { WidgetProps } from '../contract';

  /** `health_summary`: the health summary of the core (the report comes from the page, not from a capability). */
  let _props: WidgetProps = $props();
  const data = getDashboardData();
</script>

{#if data?.health}
  <div class="health"><HealthWidget kind="summary" report={data.health} devices={data.devices} /></div>
{/if}

<style>
  .health {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
  }
</style>
