<script lang="ts">
  import { str } from '$lib/devices';
  import { namedIcon } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { createCountdownClock } from '../countdown.svelte';
  import { shows } from '../display';
  import { timerText, timerView } from '../ha-widgets';
  import { tileName, unavailableReason } from './describe';
  import { roomOf, useSectionRoom } from '../room-name';
  import TileBody from './TileBody.svelte';

  /**
   * `timer`: a timer sensor as a tile. Active: live countdown from
   * `finishes_at` (mm:ss, h:mm:ss; ticks every second, stops at 0); paused:
   * the remaining time; idle: the idle text (`idle_text`, default "Aus").
   * Tap shows the details. Display: `icon`, `show_state`.
   */
  let { bound, config, host, size }: WidgetProps = $props();

  const section = useSectionRoom();
  const b = $derived(bound[0]);
  const room = $derived(b ? roomOf(section(), b.device) : '');
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const clock = createCountdownClock(() => {
    const v = s ? timerView(s.reported, 0) : undefined;
    return v?.status === 'active' ? v.finishesAt : undefined;
  });
  const view = $derived(s ? timerView(s.reported, clock.now) : undefined);
  const icon = $derived(
    namedIcon(typeof config.icon === 'string' ? config.icon : null) ??
      namedIcon(view?.status === 'paused' ? 'mdi:timer-pause-outline' : view?.status === 'active' ? 'mdi:timer' : 'mdi:timer-outline')!
  );
</script>

{#if b && s && view}
  <TileBody
    {host}
    capId={b.cap.id}
    name={tileName(b, config, room)}
    fullName={tileName(b, config)}
    {icon}
    text={timerText(view, host.t, str(config, 'idle_text') ?? '')}
    showState={shows(config, 'show_state')}
    active={view.status === 'active'}
    pending={s.pending}
    unavailable={s.availability === 'unavailable'}
    reason={unavailableReason(s, host.t)}
    scale={size.h >= 2 ? 'xl' : 'l'}
    wide={size.w >= 2}
  />
{/if}
