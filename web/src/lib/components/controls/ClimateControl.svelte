<script lang="ts">
  import { valueLabel } from '$lib/widgets/builtin/describe';
  import { num, str } from '$lib/devices';
  import { formatNumber, t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run }: ControlProps = $props();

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
  // The plugin's label (mode_labels, system language), else a known translation, else the raw mode.
  const label = (m: string) => {
    const own = valueLabel(cap, m, 'mode_labels');
    if (own) return own;
    const k = `climate_modes.${m}`;
    const s = t(k);
    return s === k ? m : s;
  };
</script>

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
