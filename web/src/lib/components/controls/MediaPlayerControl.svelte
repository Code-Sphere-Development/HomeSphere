<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const playing = $derived(bool(current.reported, 'playing'));
  const volume = $derived(num(current.reported, 'volume'));
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
  {#if playing !== undefined}<span class="meta">{playing ? t('state.playing') : t('state.paused')}</span>{/if}
</div>
<div class="row">
  {#each ['previous', playing ? 'pause' : 'play', 'next'].filter((c) => commands.includes(c)) as c (c)}
    <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{t(`commands.${c}`)}</button>
  {/each}
</div>
{#if commands.includes('set_volume')}
<label class="field">
  <span>{t('controls.volume')}{volume !== undefined ? `: ${volume} %` : ''}</span>
  <input
    type="range"
    min="0"
    max="100"
    step="1"
    value={volume ?? 0}
    {disabled}
    onchange={(e) => run('set_volume', { value: Number(e.currentTarget.value) })}
  />
</label>
{/if}
