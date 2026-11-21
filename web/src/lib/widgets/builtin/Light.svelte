<script lang="ts">
  import { num } from '$lib/devices';
  import type { WidgetProps } from '../contract';
  import { isReadOnly } from './describe';
  import Tile from './Tile.svelte';

  /** `light`: tap switches; with two rows or more the brightness is set directly on the tile. */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const brightness = $derived(s ? num(s.reported, 'brightness') : undefined);
  const slider = $derived(
    !!b && !!s && props.size.h >= 2 && (b.cap.commands ?? []).includes('set_brightness') && !isReadOnly(props.readOnly, b.cap)
  );
</script>

<Tile {...props}>
  {#snippet children()}
    {#if slider && b && s}
      <input
        type="range"
        class="level"
        min="0"
        max="100"
        step="1"
        value={brightness ?? 0}
        aria-label={props.host.t('controls.brightness')}
        aria-valuetext={brightness !== undefined ? `${brightness} %` : undefined}
        disabled={s.availability === 'unavailable'}
        onchange={(e) => {
          const el = e.currentTarget;
          // Cancelled, refused or failed: the slider goes back to the brightness the light reports.
          props.host
            .command(b.cap.id, 'set_brightness', { value: Number(el.value) })
            .catch(() => (el.value = String(brightness ?? 0)));
        }}
      />
    {/if}
  {/snippet}
</Tile>

<style>
  .level {
    width: 100%;
    min-height: 2.75rem;
    margin: 0;
    accent-color: currentColor;
  }
</style>
