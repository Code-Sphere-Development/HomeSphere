<script lang="ts">
  import { bool, num } from '$lib/devices';
  import type { WidgetProps } from '../contract';
  import { isReadOnly } from './describe';
  import Tile from './Tile.svelte';

  /**
 * `light`: tap switches; with two rows or more the brightness is set
 * directly on the tile. Pill style: a drag across the pill (or arrow keys)
 * sets the brightness of a dimmable light, with a fill showing the level;
 * the default style does the same in one row (from two rows a slider).
 */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const brightness = $derived(s ? num(s.reported, 'brightness') : undefined);
  const pill = $derived(props.config.style === 'pill');
  const dimmable = $derived(!!b && (b.cap.commands ?? []).includes('set_brightness') && !isReadOnly(props.readOnly, b.cap));
  /** The level behind a pill: 0 while off (100 when it is on without reporting one). */
  const fillable = $derived(pill || (props.size.h < 2 && props.config.layout !== 'vertical'));
  const level = $derived(fillable && dimmable && s ? (bool(s.reported, 'on') === false ? 0 : Math.min(100, Math.max(0, brightness ?? 100))) : undefined);
  const slider = $derived(
    !pill && !!b && !!s && props.size.h >= 2 && (b.cap.commands ?? []).includes('set_brightness') && !isReadOnly(props.readOnly, b.cap)
  );
</script>

<Tile
  {...props}
  {level}
  showLevel={level !== undefined}
  onlevel={pill && level !== undefined && b ? (v: number) => void props.host.command(b.cap.id, 'set_brightness', { value: v }).catch(() => {}) : undefined}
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
