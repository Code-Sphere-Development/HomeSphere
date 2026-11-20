<script lang="ts">
  import { num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands }: ControlProps = $props();

  const value = $derived(num(current.reported, 'value'));
  const attr = (k: string) => (typeof cap.attributes[k] === 'number' ? (cap.attributes[k] as number) : undefined);
  const unit = $derived(typeof cap.attributes.unit === 'string' ? cap.attributes.unit : '');
</script>

{#if commands.includes('set_value')}
<label class="field">
  <span>{t('controls.value')}{unit ? ` (${unit})` : ''}</span>
  <input
    type="number"
    min={attr('min')}
    max={attr('max')}
    step={attr('step') ?? 'any'}
    value={value ?? ''}
    {disabled}
    onchange={(e) => {
      const v = Number(e.currentTarget.value);
      if (e.currentTarget.value !== '' && Number.isFinite(v)) run('set_value', { value: v });
    }}
  />
</label>
{/if}
