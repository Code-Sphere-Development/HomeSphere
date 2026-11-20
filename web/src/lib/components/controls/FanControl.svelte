<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const pct = $derived(num(current.reported, 'percentage'));
</script>

<div class="row">
  <OnOffSwitch {on} {disabled} label={cap.name} onchange={(v) => run(v ? 'turn_on' : 'turn_off')} />
</div>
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
