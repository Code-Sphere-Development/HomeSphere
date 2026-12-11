<script lang="ts">
  import { mdiFormatListChecks } from '@mdi/js';
  import { formatNumber } from '$lib/i18n';
  import { taskDue } from '$lib/tasks';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /** `info_tasks`: open tasks due today and overdue over the lists the viewer may see ("–" without any list). */
  let { config, host }: WidgetProps = $props();

  const data = $derived($taskDue.status === 'ready' ? $taskDue.data : null);
  const show = (n: number | undefined) => (data && data.lists > 0 && n !== undefined ? formatNumber(n) : '–');
</script>

<ChipBody
  labelPosition={labelPosition(config)}
  icon={mdiFormatListChecks}
  pairs={[
    { value: show(data?.due_today), label: host.t('widgets.info.tasks.due_today') },
    { value: show(data?.overdue), label: host.t('widgets.info.tasks.overdue') }
  ]}
/>
