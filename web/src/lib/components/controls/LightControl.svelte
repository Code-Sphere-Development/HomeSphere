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
  let { cap, current, disabled, isGroup, commands, run, part }: ControlProps = $props();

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
  const powerDisabled = $derived(disabled || !commands.includes('turn_on') || !commands.includes('turn_off'));
  // The row of the device page: on/off by turn_on/turn_off, else by toggle (a light that offers only that).
  const canToggle = $derived(commands.includes('toggle'));
  const partPowerDisabled = $derived(disabled || !(commands.includes('turn_on') || commands.includes('turn_off') || canToggle));
  function partPower(v: boolean) {
    if (commands.includes('turn_on') && commands.includes('turn_off')) run(v ? 'turn_on' : 'turn_off');
    else if (canToggle) run('toggle');
    else run(v ? 'turn_on' : 'turn_off');
  }
  // A part's row exists by its command; without a reported value it shows a dash and a start value.
  const startKelvin = $derived(Math.round((minK + maxK) / 2));
  // aria-label of a part's control: "<capability>: <part>".
  const partLabel = (key: string) => `${cap.name}: ${t(key)}`;

  function setBrightness(value: number) {
    sentBrightness = value;
    run('set_brightness', { value });
  }
  function setKelvin(value: number) {
    sentKelvin = value;
    run('set_color_temp', { kelvin: value });
  }
  function setColor(rgb: string) {
    sentColor = rgb;
    run('set_color', { rgb });
  }
</script>

{#if part}
  <!-- One row of the device page: only this part, the bare control with its value; the row's name is the part's. -->
  {#if part === 'power'}
    <span class="part">
      {#if isGroup && onCount !== undefined && members !== undefined}
        <span class="meta">{t('controls.group_count', { on: onCount, total: members })}</span>
      {/if}
      <OnOffSwitch compact {on} disabled={partPowerDisabled} label={partLabel('controls.power')} onchange={partPower} />
    </span>
  {:else if part === 'brightness' && commands.includes('set_brightness')}
    <span class="part">
      <input
        class="part-range"
        type="range"
        min="0"
        max="100"
        step="1"
        aria-label={partLabel('controls.brightness')}
        value={brightness ?? 0}
        {disabled}
        onchange={(e) => setBrightness(Number(e.currentTarget.value))}
      />
      <span class="value">{brightness !== undefined ? `${brightness} %` : '–'}</span>
    </span>
  {:else if part === 'color_temp' && commands.includes('set_color_temp')}
    <span class="part">
      <input
        class="part-range"
        type="range"
        min={minK}
        max={maxK}
        step="50"
        aria-label={partLabel('controls.color_temp')}
        value={kelvin ?? startKelvin}
        {disabled}
        onchange={(e) => setKelvin(Number(e.currentTarget.value))}
      />
      <span class="value">{kelvin !== undefined ? `${kelvin} K` : '–'}</span>
    </span>
  {:else if part === 'color' && commands.includes('set_color')}
    <span class="part">
      <input type="color" aria-label={partLabel('controls.color')} value={color ?? '#ffffff'} {disabled} onchange={(e) => setColor(e.currentTarget.value)} />
      <span class="value hex">{color?.toUpperCase() ?? '–'}</span>
    </span>
  {/if}
{:else}
<div class="row">
  <OnOffSwitch
    {on}
    disabled={powerDisabled}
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
      onchange={(e) => setBrightness(Number(e.currentTarget.value))}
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
      onchange={(e) => setKelvin(Number(e.currentTarget.value))}
    />
  </label>
{/if}
{#if commands.includes('set_color') && color !== undefined}
  <label class="field inline color">
    <span>{t('controls.color')}</span>
    <input type="color" value={color} {disabled} onchange={(e) => setColor(e.currentTarget.value)} />
    <span class="hex">{color.toUpperCase()}</span>
  </label>
{/if}
{/if}

<style>
  .part {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  /* Same width as a dropdown in the device page rows. */
  .part-range {
    width: 10rem;
    max-width: 100%;
  }
  .part .value {
    min-width: 3.25rem;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  .part .hex {
    min-width: 0;
    font-size: 0.8rem;
  }
  @media (max-width: 600px) {
    .part-range {
      width: min(7rem, 35vw);
    }
  }
  .color .hex {
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
    font-weight: 400;
  }
</style>
