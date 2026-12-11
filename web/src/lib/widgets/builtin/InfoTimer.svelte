<script lang="ts">
  import { str } from '$lib/devices';
  import { namedIcon } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { createCountdownClock } from '../countdown.svelte';
  import { timerText, timerView } from '../ha-widgets';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';
  import { tileName } from './describe';

  /**
   * `info_timer`: a timer sensor as a chip ("04:12 Waschmaschine"): live
   * countdown while active, remaining time while paused, `idle_text`
   * ("Aus") when idle. A click opens the details.
   */
  let { bound, config, host }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const clock = createCountdownClock(() => {
    const v = s ? timerView(s.reported, 0) : undefined;
    return v?.status === 'active' ? v.finishesAt : undefined;
  });
  const view = $derived(s ? timerView(s.reported, clock.now) : undefined);
  const text = $derived.by(() => {
    if (!s || !view) return '–';
    return s.availability === 'unavailable' ? host.t('tile.unavailable') : timerText(view, host.t, str(config, 'idle_text') ?? '');
  });
  const icon = $derived(
    namedIcon(typeof config.icon === 'string' ? config.icon : null) ??
      namedIcon(view?.status === 'paused' ? 'mdi:timer-pause-outline' : view?.status === 'active' ? 'mdi:timer' : 'mdi:timer-outline')!
  );
</script>

{#if b}
  <ChipBody labelPosition={labelPosition(config)} {icon} pairs={[{ value: text, label: tileName(b, config) }]} onclick={() => host.openDetails(b.cap.id)} />
{/if}
