<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { label } from '$lib/admin/format';
  import { valueLabel } from '$lib/widgets/builtin/describe';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands, compact = false }: ControlProps = $props();

  const option = $derived(str(current.reported, 'option'));
  // The plugin's order is the options' meaning (e.g. low, medium, high).
  const options = $derived.by(() => {
    const o = Array.isArray(cap.attributes.options) ? (cap.attributes.options as unknown[]).map(String) : [];
    if (option && !o.includes(option)) o.push(option);
    return o;
  });
  // The plugin's label in the system language, else a known translation, else the raw option; the value sent stays raw.
  const text = (o: string) => valueLabel(cap, o) ?? label('state_values', o);
</script>

{#snippet dropdown(name?: string)}
  <select aria-label={name} class:compact-select={compact} value={option ?? ''} {disabled} onchange={(e) => run('select_option', { option: e.currentTarget.value })}>
    {#if !option}<option value="" disabled>–</option>{/if}
    {#each options as o (o)}<option value={o}>{text(o)}</option>{/each}
  </select>
{/snippet}

{#if commands.includes('select_option')}
  {#if compact}
    <!-- Device page row: the name is the row's, so only the dropdown. -->
    {@render dropdown(cap.name)}
  {:else}
    <label class="field">
      <span>{t('controls.option')}</span>
      {@render dropdown()}
    </label>
  {/if}
{/if}

<style>
  /* Device page row: one width for all dropdowns; long options are cut in the closed field. */
  .compact-select {
    width: 10rem;
    max-width: 100%;
    text-overflow: ellipsis;
  }
  @media (max-width: 600px) {
    .compact-select {
      width: min(9rem, 45vw);
    }
  }
</style>
