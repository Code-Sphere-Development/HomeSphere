<script lang="ts">
  import { field, str } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current }: ControlProps = $props();

  const value = $derived(field(current.reported, 'value'));
  const unit = $derived(str(current.reported, 'unit') ?? (typeof cap.attributes.unit === 'string' ? cap.attributes.unit : ''));
  const text = $derived(
    typeof value === 'number' ? formatNumber(value, { maximumFractionDigits: 2 }) : value == null ? '–' : String(value)
  );
</script>

<p class="value big">{text}{unit ? ` ${unit}` : ''}</p>
