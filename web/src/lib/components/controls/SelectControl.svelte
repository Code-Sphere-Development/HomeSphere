<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands }: ControlProps = $props();

  const option = $derived(str(current.reported, 'option'));
  // The plugin's order is the options' meaning (e.g. low, medium, high).
  const options = $derived.by(() => {
    const o = Array.isArray(cap.attributes.options) ? (cap.attributes.options as unknown[]).map(String) : [];
    if (option && !o.includes(option)) o.push(option);
    return o;
  });
</script>

{#if commands.includes('select_option')}
<label class="field">
  <span>{t('controls.option')}</span>
  <select value={option ?? ''} {disabled} onchange={(e) => run('select_option', { option: e.currentTarget.value })}>
    {#if !option}<option value="" disabled>–</option>{/if}
    {#each options as o (o)}<option value={o}>{o}</option>{/each}
  </select>
</label>
{/if}
