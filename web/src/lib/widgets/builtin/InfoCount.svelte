<script lang="ts">
  import { formatNumber } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import { infoDisplayType, isActive } from '../aggregate';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /**
   * `info_count`: how many of the capabilities of a display type are active
   * ("3 Lichter an"). `bound` holds exactly what is counted: the viewer's
   * own capabilities of that type (no groups), so the number never reveals
   * more than the viewer may see. Without any: "–".
   */
  let { config, bound, host }: WidgetProps = $props();

  const dt = $derived(infoDisplayType({ config }));
  const count = $derived(bound.filter((b) => {
    const s = host.state(b.cap.id);
    return s ? isActive(dt, s) : false;
  }).length);
</script>

<ChipBody
  labelPosition={labelPosition(config)}
  icon={iconPath(null, dt)}
  pairs={[{ value: bound.length === 0 ? '–' : formatNumber(count), label: host.t(`widgets.info.count.${dt}`) }]}
/>
