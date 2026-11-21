<script lang="ts">
  import { formatEvent } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  /** Last occurrence of an event capability (e.g. a button press); view only. */
  let { current }: ControlProps = $props();

  const text = $derived(formatEvent(current, t) || t('events.none'));
</script>

<p class="value">{text}</p>
