<script lang="ts">
  import { iconPath } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { describe, tileName, unavailableReason } from './describe';
  import { roomOf, useSectionRoom } from '../room-name';
  import TileBody from './TileBody.svelte';

  /** `value`: one measured value, large ("21,5 °C"); tap shows the details. */
  let { bound, config, host, size }: WidgetProps = $props();

  const section = useSectionRoom();
  const b = $derived(bound[0]);
  const room = $derived(b ? roomOf(section(), b.device) : '');
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const d = $derived(b && s ? describe(b.cap, s, host.t) : null);
</script>

{#if b && s && d}
  <TileBody
    {host}
    capId={b.cap.id}
    name={tileName(b, config, room)}
    fullName={tileName(b, config)}
    icon={iconPath(typeof config.icon === 'string' ? config.icon : null, b.cap.display_type)}
    text={d.text}
    active={d.active}
    pending={s.pending}
    unavailable={s.availability === 'unavailable'}
    reason={unavailableReason(s, host.t)}
    scale="xl"
    wide={size.w >= 2}
  />
{/if}
