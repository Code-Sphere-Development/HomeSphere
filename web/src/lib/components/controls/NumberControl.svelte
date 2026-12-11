<script lang="ts">
  import { num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands, compact = false }: ControlProps = $props();

  const value = $derived(num(current.reported, 'value'));
  const attr = (k: string) => (typeof cap.attributes[k] === 'number' ? (cap.attributes[k] as number) : undefined);
  const unit = $derived(typeof cap.attributes.unit === 'string' ? cap.attributes.unit : '');
</script>

{#snippet input(name?: string)}
  <input
    type="number"
    aria-label={name}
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
{/snippet}

{#if commands.includes('set_value')}
  {#if compact}
    <!-- Device page row: the input with its unit behind it, the name is the row's. -->
    <span class="compact-number">
      {@render input(cap.name)}
      {#if unit}<span class="unit">{unit}</span>{/if}
    </span>
  {:else}
    <label class="field">
      <span>{t('controls.value')}{unit ? ` (${unit})` : ''}</span>
      {@render input()}
    </label>
  {/if}
{/if}

<style>
  .compact-number {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  .compact-number input {
    width: 5.5rem;
    text-align: right;
  }
  .unit {
    color: var(--color-text-muted);
  }
</style>
