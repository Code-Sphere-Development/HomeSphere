<script lang="ts">
  import { num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { current, disabled, run }: ControlProps = $props();

  const position = $derived(num(current.reported, 'position'));
</script>

<div class="row">
  <button type="button" class="secondary" {disabled} onclick={() => run('open')}>{t('commands.open')}</button>
  <button type="button" class="secondary" {disabled} onclick={() => run('stop')}>{t('commands.stop')}</button>
  <button type="button" class="secondary" {disabled} onclick={() => run('close')}>{t('commands.close')}</button>
</div>
<label class="field">
  <span>{t('controls.position')}{position !== undefined ? `: ${position} %` : ''}</span>
  <input
    type="range"
    min="0"
    max="100"
    step="1"
    value={position ?? 0}
    {disabled}
    onchange={(e) => run('set_position', { value: Number(e.currentTarget.value) })}
  />
</label>
