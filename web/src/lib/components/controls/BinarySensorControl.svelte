<script lang="ts">
  import { bool } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  // Wording per display type: a door is open, a motion sensor sees motion.
  const kind = $derived(['door', 'window', 'motion', 'water', 'smoke', 'co', 'connectivity', 'presence'].includes(cap.display_type) ? cap.display_type : 'default');
</script>

<p class="value big">{on === undefined ? t('state.unknown') : t(`binary.${kind}.${on ? 'on' : 'off'}`)}</p>
