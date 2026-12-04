<script lang="ts">
  import { bool, num, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  /**
   * light, and light groups. A group reports only on / on_count / member_count,
   * so its brightness, colour and colour temperature start at defaults and
   * then show the value last sent from here; the server sends a command only
   * to the members that support it.
   */
  let { cap, current, disabled, isGroup, commands, run }: ControlProps = $props();

  let sentBrightness = $state<number>();
  let sentKelvin = $state<number>();
  let sentColor = $state<string>();
  const onCount = $derived(num(current.reported, 'on_count'));
  const members = $derived(num(current.reported, 'member_count'));

  const minK = $derived(Math.max(1500, Number(cap.attributes.min_kelvin) || 2000));
  const maxK = $derived(Math.min(9000, Number(cap.attributes.max_kelvin) || 6500));
  const on = $derived(bool(current.reported, 'on'));
  const brightness = $derived(num(current.reported, 'brightness') ?? sentBrightness);
  const kelvin = $derived(
    num(current.reported, 'color_temp') ?? sentKelvin ?? (isGroup ? Math.round((minK + maxK) / 2) : undefined)
  );
  const color = $derived(str(current.reported, 'color') ?? sentColor ?? (isGroup ? '#ffffff' : undefined));
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
  {#if isGroup && onCount !== undefined && members !== undefined}
    <span class="meta">{t('controls.group_count', { on: onCount, total: members })}</span>
  {/if}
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
      onchange={(e) => {
        sentBrightness = Number(e.currentTarget.value);
        run('set_brightness', { value: sentBrightness });
      }}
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
      onchange={(e) => {
        sentKelvin = Number(e.currentTarget.value);
        run('set_color_temp', { kelvin: sentKelvin });
      }}
    />
  </label>
{/if}
{#if commands.includes('set_color') && color !== undefined}
  <label class="field inline color">
    <span>{t('controls.color')}</span>
    <input type="color" value={color} {disabled} onchange={(e) => {
        sentColor = e.currentTarget.value;
        run('set_color', { rgb: sentColor });
      }} />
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
