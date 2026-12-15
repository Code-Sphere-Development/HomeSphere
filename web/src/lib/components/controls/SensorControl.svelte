<script lang="ts">
  import { field, str } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import SensorHistory from './SensorHistory.svelte';
  import type { ControlProps } from './types';

  let { cap, current, history = false }: ControlProps = $props();

  const value = $derived(field(current.reported, 'value'));
  const unit = $derived(str(current.reported, 'unit') ?? (typeof cap.attributes.unit === 'string' ? cap.attributes.unit : ''));
  const text = $derived(
    typeof value === 'number' ? formatNumber(value, { maximumFractionDigits: 2 }) : value == null ? '–' : String(value)
  );
</script>

<p class="value big">{text}{unit ? ` ${unit}` : ''}</p>
{#if history && typeof value === 'number'}
  <SensorHistory capId={cap.id} {unit} reportedAt={current.reported_at} />
{/if}
