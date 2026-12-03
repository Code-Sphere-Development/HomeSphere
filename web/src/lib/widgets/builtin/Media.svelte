<script lang="ts">
  import { mdiPause, mdiPlay, mdiSkipNext, mdiSkipPrevious } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { bool } from '$lib/devices';
  import type { WidgetProps } from '../contract';
  import { isReadOnly } from './describe';
  import MediaCard from './MediaCard.svelte';
  import Tile from './Tile.svelte';

  /** `media`: "Spielt" / "Pausiert" / "Aus"; tap switches on/off; with two rows: previous, play/pause, next; with three rows or more: the large card (MediaCard). */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const on = $derived(s ? bool(s.reported, 'on') : undefined);
  const playing = $derived(s ? bool(s.reported, 'playing') : undefined);
  const buttons = $derived.by(() => {
    if (!b || props.size.h < 2 || isReadOnly(props.readOnly, b.cap) || on === false) return [];
    const offered = b.cap.commands ?? [];
    return [
      { name: 'previous', icon: mdiSkipPrevious },
      playing ? { name: 'pause', icon: mdiPause } : { name: 'play', icon: mdiPlay },
      { name: 'next', icon: mdiSkipNext }
    ].filter((c) => offered.includes(c.name));
  });
  const run = (name: string) => b && void props.host.command(b.cap.id, name).catch(() => {});
</script>

{#if props.size.h >= 3}
  <MediaCard {...props} />
{:else}
<Tile {...props}>
  {#snippet children()}
    {#if buttons.length > 0 && s}
      <div class="buttons">
        {#each buttons as c (c.name)}
          <button type="button" class="secondary" disabled={s.availability === 'unavailable'} onclick={() => run(c.name)}>
            <Icon path={c.icon} size="1.35rem" label={props.host.t(`commands.${c.name}`)} />
          </button>
        {/each}
      </div>
    {/if}
  {/snippet}
</Tile>
{/if}

<style>
  .buttons {
    display: flex;
    gap: var(--space-2);
  }
  .buttons button {
    flex: 1;
    min-height: 2.75rem;
    padding: 0;
    display: inline-grid;
    place-items: center;
  }
</style>
