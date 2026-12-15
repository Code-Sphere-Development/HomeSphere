<script lang="ts">
  import { bool, num, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  /**
   * light, and light groups. A group reports only on / on_count / member_count,
   * so its brightness, colour and colour temperature start at defaults and
   * then show the value last sent from here; the server sends a command only
   * to the members that support it.
   */
  let { cap, current, disabled, isGroup, commands, run, part, detail = false }: ControlProps = $props();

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

  // Detail dialog. The colour temperature is in kelvin (small = warm, large = cold), so the gradient
  // runs warm → cold from the minimum to the maximum; the quick choices stay inside what the light can.
  const clampK = (k: number) => Math.min(maxK, Math.max(minK, k));
  const LIGHT_COLORS = [
    { key: 'warm', kelvin: 2700 },
    { key: 'neutral', kelvin: 4000 },
    { key: 'daylight', kelvin: 6500 }
  ] as const;
  const BRIGHTNESS_STEPS = [25, 50, 100];
  // Dragging shows its value at once; the command goes out when the finger lifts.
  let dragBrightness = $state<number>();
  let dragKelvin = $state<number>();
  const shownBrightness = $derived(dragBrightness ?? brightness);
  const shownKelvin = $derived(dragKelvin ?? kelvin);
  const pct = (v: number | undefined, lo: number, hi: number) => (v === undefined ? 0 : Math.min(100, Math.max(0, ((v - lo) / (hi - lo)) * 100)));
  // A word for the temperature, the number stays small behind it.
  const kelvinWord = (k: number) => t(`controls.color_${k < 3500 ? 'warm' : k < 5000 ? 'neutral' : 'daylight'}`);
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
{:else if detail}
  <div class="detail">
    <div class="top">
      <span class="state">
        {on === undefined ? t('state.unknown') : on ? t('state.on') : t('state.off')}{#if isGroup && onCount !== undefined && members !== undefined}
          · {t('controls.group_count', { on: onCount, total: members })}{/if}
      </span>
      <button
        type="button"
        role="switch"
        class="power"
        class:on
        aria-checked={on === true}
        aria-label={cap.name}
        disabled={powerDisabled}
        onclick={() => run(on ? 'turn_off' : 'turn_on')}><Icon path={appIcons.power} size="1.5rem" /></button
      >
    </div>
    {#if commands.includes('set_brightness')}
      <div class="slider">
        <span class="label">{t('controls.brightness')}</span>
        <div class="big" class:off={disabled} style:--fill="{shownBrightness ?? 0}%">
          <span class="value">{shownBrightness !== undefined ? `${shownBrightness} %` : '–'}</span>
          <input
            type="range"
            min="0"
            max="100"
            step="1"
            aria-label={t('controls.brightness')}
            aria-valuetext={shownBrightness !== undefined ? `${shownBrightness} %` : undefined}
            value={shownBrightness ?? 0}
            {disabled}
            oninput={(e) => (dragBrightness = Number(e.currentTarget.value))}
            onchange={(e) => {
              setBrightness(Number(e.currentTarget.value));
              dragBrightness = undefined;
            }}
          />
        </div>
      </div>
    {/if}
    {#if commands.includes('set_color_temp') && kelvin !== undefined}
      <div class="slider">
        <span class="label ct-label">
          <span>{t('controls.light_color')}</span>
          <span class="ct-value"><strong>{kelvinWord(shownKelvin ?? kelvin)}</strong> · {shownKelvin ?? kelvin} K</span>
        </span>
        <div class="big ct" class:off={disabled} style:--pos="{pct(shownKelvin, minK, maxK)}%">
          <span class="marker" aria-hidden="true"></span>
          <input
            type="range"
            min={minK}
            max={maxK}
            step="50"
            aria-label={t('controls.light_color')}
            aria-valuetext={`${kelvinWord(shownKelvin ?? kelvin)}, ${shownKelvin ?? kelvin} K`}
            value={shownKelvin ?? kelvin}
            {disabled}
            oninput={(e) => (dragKelvin = Number(e.currentTarget.value))}
            onchange={(e) => {
              setKelvin(Number(e.currentTarget.value));
              dragKelvin = undefined;
            }}
          />
        </div>
      </div>
    {/if}
    {#if commands.includes('set_brightness')}
      <div class="chips" role="group" aria-label={t('controls.brightness')}>
        {#each BRIGHTNESS_STEPS as p (p)}
          <button
            type="button"
            class="chip secondary"
            aria-pressed={brightness === p}
            aria-label={t('controls.quick_brightness', { percent: p })}
            {disabled}
            onclick={() => setBrightness(p)}>{p} %</button
          >
        {/each}
      </div>
    {/if}
    {#if commands.includes('set_color_temp')}
      <div class="chips" role="group" aria-label={t('controls.light_color')}>
        {#each LIGHT_COLORS as c (c.key)}
          {@const k = clampK(c.kelvin)}
          <button type="button" class="chip secondary" aria-pressed={kelvin === k} {disabled} onclick={() => setKelvin(k)}>{t(`controls.color_${c.key}`)}</button>
        {/each}
      </div>
    {/if}
    {#if commands.includes('set_color') && color !== undefined}
      <label class="color-field">
        <span class="label">{t('controls.color')}</span>
        <span class="color-row">
          <input type="color" value={color} {disabled} onchange={(e) => setColor(e.currentTarget.value)} />
          <span class="hex">{color.toUpperCase()}</span>
        </span>
      </label>
    {/if}
  </div>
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
  /* The colours of a lit light tile (blue, see Tile.svelte / TileBody.svelte): on = tile colour, off = neutral. */
  .detail {
    --light-on: var(--color-tile-blue);
    --light-on-text: var(--color-tile-icon);
    display: grid;
    gap: var(--space-3);
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
  }
  .state {
    font-weight: 600;
  }
  .power {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 3rem;
    height: 3rem;
    min-height: 0;
    padding: 0;
    border-radius: 50%;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text);
  }
  .power.on {
    background: var(--light-on);
    border-color: var(--light-on);
    color: var(--light-on-text);
  }
  .power:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .slider {
    display: grid;
    gap: var(--space-1);
  }
  .label {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    font-weight: 600;
  }
  /* A wide track the thumb can hit; the real range input lies invisibly over it (keyboard, screen reader, touch). */
  .big {
    position: relative;
    display: flex;
    align-items: center;
    min-height: 2.75rem;
    border-radius: var(--radius-m);
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    overflow: hidden;
    --light-warm: #ffb45e;
    --light-cold: #bcd9ff;
  }
  .big:not(.ct)::before {
    content: '';
    position: absolute;
    inset: 0 auto 0 0;
    width: var(--fill);
    /* like the level fill of a tile: tinted, so the value on top stays readable */
    background: color-mix(in srgb, var(--light-on) 38%, transparent);
  }
  .big.ct {
    background: linear-gradient(90deg, var(--light-warm), var(--light-cold));
  }
  .big .marker {
    position: absolute;
    top: 0.3rem;
    bottom: 0.3rem;
    left: clamp(0.4rem, var(--pos), calc(100% - 0.4rem));
    width: 0.35rem;
    transform: translateX(-50%);
    border-radius: 0.2rem;
    background: var(--color-surface-raised);
    box-shadow: 0 0 0 1px rgb(0 0 0 / 0.45);
  }
  .big .value {
    position: relative;
    padding: 0 var(--space-3);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    color: var(--light-on-text);
    pointer-events: none;
  }
  .big:not(.ct) .value {
    color: var(--color-text);
  }
  .ct-label {
    display: flex;
    justify-content: space-between;
    gap: var(--space-3);
  }
  .ct-value {
    font-variant-numeric: tabular-nums;
  }
  .ct-value strong {
    color: var(--color-text);
  }
  .big input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }
  .big:has(input:focus-visible) {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .big.off {
    opacity: 0.6;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .chip {
    min-height: 2.5rem;
    padding: 0 var(--space-3);
    border-radius: 999px;
    font-size: var(--font-size-m);
  }
  .chip[aria-pressed='true'] {
    background: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-accent-text);
  }
  .color-field {
    display: grid;
    gap: var(--space-1);
  }
  .color-row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
  }
  .color-row input[type='color'] {
    width: 100%;
    max-width: 12rem;
    height: 2.75rem;
    padding: 0.15rem;
    cursor: pointer;
  }
  .color-row .hex {
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  @media (prefers-reduced-motion: no-preference) {
    .big::before {
      transition: width 0.12s linear;
    }
  }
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
