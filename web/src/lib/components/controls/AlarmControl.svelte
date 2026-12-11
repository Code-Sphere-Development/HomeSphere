<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import ConfirmSlider from './ConfirmSlider.svelte';
  import type { ControlProps } from './types';

  /**
   * Alarm: picking a mode does nothing by itself; only swiping the slider
   * to the end sends it.
   */
  let { current, disabled, commands, run, compact = false }: ControlProps = $props();

  const mode = $derived(str(current.reported, 'mode'));
  // The command that leads to the current mode is not offered again.
  const resultOf: Record<string, string> = {
    arm_home: 'armed_home',
    arm_away: 'armed_away',
    arm_night: 'armed_night',
    disarm: 'disarmed'
  };
  const choices = $derived(commands.filter((c) => resultOf[c] !== mode));
  let chosen = $state('');
  const name = `alarm-${Math.random().toString(36).slice(2)}`;
  const modeLabel = (m: string) => {
    const k = `alarm_modes.${m}`;
    const s = t(k);
    return s === k ? m : s;
  };
</script>

{#if !compact}
<p class="value big">
  {#if mode}
    <Icon path={mode === 'disarmed' ? appIcons.disarmed : appIcons.armed} />
    {modeLabel(mode)}
  {:else}
    {t('state.unknown')}
  {/if}
</p>
{/if}
<fieldset class="choices" {disabled}>
  <legend>{t('controls.choose_mode')}</legend>
  {#each choices as c (c)}
    <label><input type="radio" {name} value={c} bind:group={chosen} />{t(`commands.${c}`)}</label>
  {/each}
</fieldset>
<ConfirmSlider
  label={t('controls.slide_to_run')}
  disabled={disabled || !chosen}
  oncomplete={() => {
    if (chosen) run(chosen, {}, true);
    chosen = '';
  }}
/>
