<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, isGroup }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  // Wording per display type: a door is open, a motion sensor sees motion.
  const kind = $derived(['door', 'window', 'motion', 'water', 'smoke', 'co', 'connectivity', 'presence'].includes(cap.display_type) ? cap.display_type : 'default');
</script>

<p class="value big">{on === undefined ? t('state.unknown') : t(`binary.${kind}.${on ? 'on' : 'off'}`)}</p>
{#if isGroup && num(current.reported, 'on_count') !== undefined && num(current.reported, 'member_count') !== undefined}
  <span class="meta">{t('controls.group_open_count', { on: num(current.reported, 'on_count') ?? 0, total: num(current.reported, 'member_count') ?? 0 })}</span>
{/if}
