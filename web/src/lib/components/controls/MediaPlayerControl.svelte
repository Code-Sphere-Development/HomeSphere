<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const playing = $derived(bool(current.reported, 'playing'));
  const volume = $derived(num(current.reported, 'volume'));
</script>

<div class="row">
  <OnOffSwitch {on} {disabled} label={cap.name} onchange={(v) => run(v ? 'turn_on' : 'turn_off')} />
  {#if playing !== undefined}<span class="meta">{playing ? t('state.playing') : t('state.paused')}</span>{/if}
</div>
<div class="row">
  <button type="button" class="secondary" {disabled} onclick={() => run('previous')}>{t('commands.previous')}</button>
  {#if playing}
    <button type="button" class="secondary" {disabled} onclick={() => run('pause')}>{t('commands.pause')}</button>
  {:else}
    <button type="button" class="secondary" {disabled} onclick={() => run('play')}>{t('commands.play')}</button>
  {/if}
  <button type="button" class="secondary" {disabled} onclick={() => run('next')}>{t('commands.next')}</button>
</div>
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
