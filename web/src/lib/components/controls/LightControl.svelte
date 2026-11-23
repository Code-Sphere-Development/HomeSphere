<script lang="ts">
  import { bool, num, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const brightness = $derived(num(current.reported, 'brightness'));
  const kelvin = $derived(num(current.reported, 'color_temp'));
  const color = $derived(str(current.reported, 'color'));
  const minK = $derived(Math.max(1500, Number(cap.attributes.min_kelvin) || 2000));
  const maxK = $derived(Math.min(9000, Number(cap.attributes.max_kelvin) || 6500));
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
</div>
{#if commands.includes('set_brightness')}
  <label class="field">
    <span>{t('controls.brightness')}{brightness !== undefined ? `: ${brightness} %` : ''}</span>
    <input
      type="range"
      min="0"
      max="100"
      step="1"
      value={brightness ?? 0}
      {disabled}
      onchange={(e) => run('set_brightness', { value: Number(e.currentTarget.value) })}
    />
  </label>
{/if}
{#if commands.includes('set_color_temp') && kelvin !== undefined}
  <label class="field">
    <span>{t('controls.color_temp')}: {kelvin} K</span>
    <input
      type="range"
      min={minK}
      max={maxK}
      step="50"
      value={kelvin}
      {disabled}
      onchange={(e) => run('set_color_temp', { kelvin: Number(e.currentTarget.value) })}
    />
  </label>
{/if}
{#if commands.includes('set_color') && color !== undefined}
  <label class="field inline color">
    <span>{t('controls.color')}</span>
    <input type="color" value={color} {disabled} onchange={(e) => run('set_color', { rgb: e.currentTarget.value })} />
    <span class="hex">{color.toUpperCase()}</span>
  </label>
{/if}

<style>
  .color .hex {
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
    font-weight: 400;
  }
</style>
