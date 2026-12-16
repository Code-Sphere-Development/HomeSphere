<script lang="ts">
  import { valueLabel } from '$lib/widgets/builtin/describe';
  import { num, str } from '$lib/devices';
  import { formatNumber, t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import ArcSlider from './ArcSlider.svelte';
  import { snap } from './arc';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run, detail = false }: ControlProps = $props();

  const mode = $derived(str(current.reported, 'mode'));
  const target = $derived(num(current.reported, 'target_temperature'));
  const currentTemp = $derived(num(current.reported, 'current_temperature'));
  const step = $derived(Number(cap.attributes.temperature_step) || 0.5);
  const minT = $derived(Number(cap.attributes.min_temperature) || 5);
  const maxT = $derived(Number(cap.attributes.max_temperature) || 30);
  const modes = $derived.by(() => {
    const m = Array.isArray(cap.attributes.modes) ? (cap.attributes.modes as unknown[]).map(String) : [];
    if (mode && !m.includes(mode)) m.push(mode);
    return m;
  });

  function setTarget(v: number) {
    run('set_target_temperature', { value: Math.min(maxT, Math.max(minT, Math.round(v / step) * step)) });
  }
  // The dial sends the value it has already snapped to the grid and wants to know how the command ended.
  function dialCommit(v: number) {
    return run('set_target_temperature', { value: v });
  }
  // The plugin's label (mode_labels, system language), else a known translation, else the raw mode.
  const label = (m: string) => {
    const own = valueLabel(cap, m, 'mode_labels');
    if (own) return own;
    const k = `climate_modes.${m}`;
    const s = t(k);
    return s === k ? m : s;
  };
  // Detail dialog: the modes as a row of keys up to four of them (one tap), else the list as ever.
  const keyRow = $derived(modes.length >= 1 && modes.length <= 4);
  const modeKeys: HTMLButtonElement[] = [];
  function onModeKey(e: KeyboardEvent, i: number) {
    const d = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (d === 0) return;
    e.preventDefault();
    const next = (i + d + modes.length) % modes.length;
    modeKeys[next]?.focus();
    run('set_mode', { mode: modes[next] });
  }
  const fmt = (v: number) => formatNumber(v, { maximumFractionDigits: 1 });
  // On the dial: one decimal as long as the device steps in fractions.
  const fmtTarget = (v: number) => formatNumber(v, { minimumFractionDigits: step < 1 ? 1 : 0, maximumFractionDigits: 1 });
  // Page up/down: a whole degree (the steps of a thermostat are 0.5 or 1, ten of them would be 5 or 10 degrees).
  // Quick choices: fixed values, only those inside the device's range and on its grid.
  let dial = $state<ReturnType<typeof ArcSlider>>();
  const quick = $derived([17, 20, 22].filter((v) => v >= minT && v <= maxT && snap(v, minT, maxT, step) === v));
  const pageStep = $derived(Math.max(step, 1));
</script>

{#if detail}
  <div class="detail">
    {#if commands.includes('set_target_temperature')}
      <ArcSlider
        bind:this={dial}
        min={minT}
        max={maxT}
        {step}
        {pageStep}
        value={target}
        {disabled}
        label={t('controls.target_label')}
        format={(v) => `${fmtTarget(v)} °C`}
        marker={currentTemp}
        oncommit={dialCommit}
      >
        {#snippet children(shown)}
          <span class="cap-name">{t('controls.target_temperature')}</span>
          <span class="big">{shown !== undefined ? fmtTarget(shown) : '–'}<span class="unit">°C</span></span>
          {#if currentTemp !== undefined}<span class="room-in">{t('controls.in_room', { value: `${fmt(currentTemp)} °C` })}</span>{/if}
        {/snippet}
      </ArcSlider>
      <div class="steps">
        <button
          type="button"
          class="round secondary"
          aria-label={t('controls.colder')}
          disabled={disabled || target === undefined}
          onclick={() => setTarget((target ?? 0) - step)}><Icon path={appIcons.minus} size="1.5rem" /></button
        >
        <button
          type="button"
          class="round secondary"
          aria-label={t('controls.warmer')}
          disabled={disabled || target === undefined}
          onclick={() => setTarget((target ?? 0) + step)}><Icon path={appIcons.plus} size="1.5rem" /></button
        >
      </div>
      {#if quick.length > 0}
        <div class="quick">
          {#each quick as v (v)}
            <button
              type="button"
              class="secondary quick-key"
              aria-label={`${t('controls.target_label')} ${fmtTarget(v)} °C`}
              aria-pressed={target === v}
              disabled={disabled || target === undefined}
              onclick={() => dial?.set(v)}>{fmtTarget(v)}°</button
            >
          {/each}
        </div>
      {/if}
    {:else if target !== undefined}
      <p class="target"><span class="big">{fmt(target)}<span class="unit">°C</span></span><span class="cap-name">{t('controls.target_temperature')}</span></p>
    {/if}
    {#if currentTemp !== undefined && !commands.includes('set_target_temperature')}
      <p class="room">{t('controls.in_room', { value: `${fmt(currentTemp)} °C` })}</p>
    {/if}
    {#if modes.length > 0 && commands.includes('set_mode')}
      {#if keyRow}
        <div class="seg" role="radiogroup" aria-label={t('controls.mode')}>
          {#each modes as m, i (m)}
            <button
              type="button"
              role="radio"
              class="seg-key"
              class:active={m === mode}
              aria-checked={m === mode}
              tabindex={m === mode || (mode === undefined && i === 0) ? 0 : -1}
              {disabled}
              bind:this={modeKeys[i]}
              onkeydown={(e) => onModeKey(e, i)}
              onclick={() => m !== mode && run('set_mode', { mode: m })}>{label(m)}</button
            >
          {/each}
        </div>
      {:else}
        <label class="field">
          <span>{t('controls.mode')}</span>
          <select value={mode ?? ''} {disabled} onchange={(e) => run('set_mode', { mode: e.currentTarget.value })}>
            {#each modes as m (m)}<option value={m}>{label(m)}</option>{/each}
          </select>
        </label>
      {/if}
    {/if}
  </div>
{:else}
{#if currentTemp !== undefined}
  <p class="value">{t('controls.current_temperature')}: {formatNumber(currentTemp, { maximumFractionDigits: 1 })} °C</p>
{/if}
{#if commands.includes('set_target_temperature')}
<div class="row">
  <button
    type="button"
    class="secondary"
    aria-label={t('controls.colder')}
    disabled={disabled || target === undefined}
    onclick={() => setTarget((target ?? 0) - step)}>−</button
  >
  <span class="target">
    {t('controls.target_temperature')}: {target !== undefined ? `${formatNumber(target, { maximumFractionDigits: 1 })} °C` : '–'}
  </span>
  <button
    type="button"
    class="secondary"
    aria-label={t('controls.warmer')}
    disabled={disabled || target === undefined}
    onclick={() => setTarget((target ?? 0) + step)}>+</button
  >
</div>
{/if}
{#if modes.length > 0 && commands.includes('set_mode')}
  <label class="field">
    <span>{t('controls.mode')}</span>
    <select value={mode ?? ''} {disabled} onchange={(e) => run('set_mode', { mode: e.currentTarget.value })}>
      {#each modes as m (m)}<option value={m}>{label(m)}</option>{/each}
    </select>
  </label>
{/if}
{/if}

<style>
  .detail {
    display: grid;
    gap: var(--space-3);
    justify-items: center;
  }
  .steps {
    display: flex;
    justify-content: center;
    gap: var(--space-5);
    margin-top: calc(-1 * var(--space-3));
  }
  .quick {
    display: flex;
    gap: var(--space-2);
    width: 100%;
  }
  .quick-key {
    flex: 1 1 0;
    min-width: 0;
    min-height: 2.75rem;
    padding: var(--space-2);
    font-weight: 600;
  }
  .quick-key[aria-pressed='true'] {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .room-in {
    color: var(--color-text-muted);
    font-size: var(--font-size-s, 0.85rem);
    line-height: 1.3;
  }
  .round {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 3.5rem;
    height: 3.5rem;
    min-height: 0;
    padding: 0;
    border-radius: 50%;
  }
  .target {
    display: grid;
    justify-items: center;
    margin: 0;
    min-width: 8rem;
  }
  .big {
    font-size: 2.75rem;
    font-weight: 700;
    line-height: 1.1;
    font-variant-numeric: tabular-nums;
  }
  .unit {
    margin-left: 0.15em;
    font-size: 0.45em;
    font-weight: 600;
    color: var(--color-text-muted);
  }
  .cap-name,
  .room {
    margin: 0;
    color: var(--color-text-muted);
    font-size: var(--font-size-m);
  }
  .room {
    margin-bottom: var(--space-2);
  }
  .seg {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: minmax(0, 1fr);
    width: 100%;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    overflow: hidden;
  }
  .seg-key {
    min-height: 2.75rem;
    padding: var(--space-2);
    border: 0;
    border-radius: 0;
    background: var(--color-surface-raised);
    color: var(--color-text);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .seg-key + .seg-key {
    border-left: 1px solid var(--color-border);
  }
  .seg-key.active {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .seg-key:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: -3px;
  }
  .detail .field {
    width: 100%;
  }
</style>
