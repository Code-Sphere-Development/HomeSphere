<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { num } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import { appIcons, iconPath } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { shows } from '../display';
  import { sliderBounds } from '../ha-widgets';
  import { isReadOnly, tileName, unitOf } from './describe';

  /**
   * `number`: a number capability as a pill-shaped slider (the fill shows
   * the value). min, max, step and unit come from the capability's
   * attributes; moving the slider sends `set_value` through the normal
   * command path, debounced (the last position only). Read-only (no control
   * level, read-only dashboard, no `set_value`): the fill only shows the
   * value. Display: `icon`, `show_value`.
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const DEBOUNCE_MS = 400;
  const SETTLE_MS = 5000;

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const range = $derived(b ? sliderBounds(b.cap.attributes) : { min: 0, max: 100, step: 1, decimals: 0 });
  const reported = $derived(s ? num(s.reported, 'value') : undefined);
  const unavailable = $derived(s?.availability === 'unavailable');
  const locked = $derived(!b || !s || unavailable || isReadOnly(readOnly, b.cap) || !(b.cap.commands ?? []).includes('set_value'));

  // The position the user chose, shown until the device reports (or the command fails).
  let draft = $state<number | undefined>(undefined);
  const shown = $derived(draft ?? reported ?? range.min);
  const pct = $derived(range.max > range.min ? Math.min(100, Math.max(0, ((shown - range.min) / (range.max - range.min)) * 100)) : 0);
  const unit = $derived(b && s ? unitOf(b.cap, s) : '');
  const valueText = $derived(
    unavailable
      ? host.t('tile.unavailable')
      : reported === undefined && draft === undefined
        ? '–'
        : `${formatNumber(shown, { minimumFractionDigits: range.decimals, maximumFractionDigits: range.decimals })}${unit ? ` ${unit}` : ''}`
  );

  let debounce: ReturnType<typeof setTimeout> | undefined;
  let settle: ReturnType<typeof setTimeout> | undefined;
  let lastReported: number | undefined;
  $effect(() => {
    // A new reported value ends the draft, unless the user is still moving.
    const r = reported;
    if (r !== lastReported) {
      lastReported = r;
      if (debounce === undefined) draft = undefined;
    }
  });
  onDestroy(() => {
    clearTimeout(debounce);
    clearTimeout(settle);
  });

  function move(v: number) {
    if (!b || locked) return;
    draft = v;
    clearTimeout(debounce);
    clearTimeout(settle);
    const id = b.cap.id;
    debounce = setTimeout(() => {
      debounce = undefined;
      host.command(id, 'set_value', { value: v }).then(
        () => (settle = setTimeout(() => (draft = undefined), SETTLE_MS)),
        () => (draft = undefined) // refused, cancelled or failed: back to what the device reports
      );
    }, DEBOUNCE_MS);
  }
</script>

{#if b && s}
  {@const name = tileName(b, config)}
  <div class="pill" class:locked class:unavailable data-testid="number-pill">
    <span class="fill" style:width="{pct}%" aria-hidden="true"></span>
    <span class="row">
      <span class="sym"><Icon path={iconPath(typeof config.icon === 'string' ? config.icon : null, b.cap.display_type)} size="1.25rem" /></span>
      <span class="name">{name}</span>
      {#if shows(config, 'show_value')}<span class="value" data-testid="number-value">{valueText}</span>{/if}
      {#if locked && !unavailable}<span class="flag"><Icon path={appIcons.readOnly} size="0.95rem" label={host.t('tile.read_only')} /></span>{/if}
    </span>
    <input
      type="range"
      min={range.min}
      max={range.max}
      step={range.step}
      value={shown}
      disabled={locked}
      aria-label={name}
      aria-valuetext={valueText}
      oninput={(e) => move(Number(e.currentTarget.value))}
    />
  </div>
{/if}

<style>
  .pill {
    position: relative;
    height: 100%;
    min-height: 2.75rem;
    box-sizing: border-box;
    overflow: hidden;
    border-radius: 999px;
    background: var(--color-surface-raised);
    color: var(--color-text);
    box-shadow: inset 0 0 0 1px var(--color-border);
  }
  .pill:focus-within {
    outline: 3px solid var(--color-focus);
    outline-offset: -3px;
  }
  .fill {
    position: absolute;
    inset-block: 0;
    inset-inline-start: 0;
    background: var(--color-on-soft);
    border-inline-end: 3px solid var(--color-on);
    transition: width 0.12s;
  }
  .row {
    position: relative;
    height: 100%;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding-inline: var(--space-3);
    pointer-events: none;
    min-width: 0;
  }
  .sym {
    flex: none;
    display: inline-flex;
    color: var(--color-text-muted);
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.875rem;
    font-weight: 600;
  }
  .value {
    flex: none;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .flag {
    flex: none;
    display: inline-flex;
    color: var(--color-text-muted);
  }
  /* The native slider covers the pill invisibly: pointer, keyboard and screen readers use it. */
  input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    opacity: 0;
    cursor: ew-resize;
  }
  input:disabled {
    cursor: default;
  }
  .locked .fill {
    background: color-mix(in srgb, var(--color-text) 8%, transparent);
    border-inline-end-color: var(--color-text-muted);
  }
  .unavailable {
    outline: 1px dashed var(--color-warn);
    outline-offset: -1px;
    color: var(--color-text-muted);
  }
  .unavailable .fill {
    display: none;
  }
  @container tile (max-width: 8rem) {
    .sym {
      display: none;
    }
    .row {
      padding-inline: var(--space-3);
    }
    .name,
    .value {
      font-size: var(--font-size-s);
    }
  }
  @container tile (max-width: 5.5rem) {
    .name {
      display: none;
    }
    .value {
      flex: 1;
      text-align: center;
    }
  }
</style>
