<script lang="ts">
  import { formatNumber } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { healthSource } from '../health-source';
  import ChipBody from './ChipBody.svelte';

  /** `info_health`: the number of open problems of the health report (the core filters it by the viewer's rights). */
  let { host }: WidgetProps = $props();

  const report = $derived($healthSource.report);
</script>

<ChipBody
  icon={iconPath('mdi:heart-pulse')}
  pairs={[{ value: report ? formatNumber(report.problems.length) : '–', label: host.t('widgets.info.health.problems') }]}
/>
