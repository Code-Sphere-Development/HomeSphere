<script lang="ts">
  import { bool, num } from '$lib/devices';
  import type { WidgetProps } from '../contract';
  import { isReadOnly } from './describe';
  import Tile from './Tile.svelte';

  /**
   * `light`: tap switches. A dimmable light is always dimmable on the
   * dashboard: from two rows (not pill style) via a slider under the tile,
   * otherwise (any style and layout, vertical too) by a drag across the
   * tile (or arrow keys) with a fill showing the level. A tap still toggles,
   * a vertical swipe still scrolls.
   */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const brightness = $derived(s ? num(s.reported, 'brightness') : undefined);
  const pill = $derived(props.config.style === 'pill');
  const dimmable = $derived(!!b && (b.cap.commands ?? []).includes('set_brightness') && !isReadOnly(props.readOnly, b.cap));
  /** From two rows (not pill style) the brightness is set by a slider; the tile itself is then not draggable (no double control). */
  const slider = $derived(!pill && !!b && !!s && props.size.h >= 2 && dimmable);
  /** The level behind the tile: 0 while off (100 when it is on without reporting one). */
  const level = $derived(dimmable && !slider && s ? (bool(s.reported, 'on') === false ? 0 : Math.min(100, Math.max(0, brightness ?? 100))) : undefined);
</script>

<Tile
  {...props}
  {level}
  showLevel={level !== undefined}
  onlevel={level !== undefined && b ? (v: number) => void props.host.command(b.cap.id, 'set_brightness', { value: v }).catch(() => {}) : undefined}
>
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
    /* The tile's active colour (blue for a light by default), not the text colour. */
    accent-color: var(--color-on, currentColor);
  }
</style>
