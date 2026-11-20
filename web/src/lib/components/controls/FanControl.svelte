<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const pct = $derived(num(current.reported, 'percentage'));
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
</div>
{#if commands.includes('set_percentage')}
<label class="field">
  <span>{t('controls.speed')}{pct !== undefined ? `: ${pct} %` : ''}</span>
  <input
    type="range"
    min="0"
    max="100"
    step="1"
    value={pct ?? 0}
    {disabled}
    onchange={(e) => run('set_percentage', { value: Number(e.currentTarget.value) })}
  />
</label>
{/if}
