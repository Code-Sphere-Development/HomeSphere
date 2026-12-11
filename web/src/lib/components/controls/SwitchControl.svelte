<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  /** switch, and every group ("3 von 5 an"). */
  let { cap, current, disabled, isGroup, run, commands, compact = false }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const onCount = $derived(num(current.reported, 'on_count'));
  const members = $derived(num(current.reported, 'member_count'));
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    {compact}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
  {#if isGroup && onCount !== undefined && members !== undefined}
    <span class="meta">{t('controls.group_count', { on: onCount, total: members })}</span>
  {/if}
</div>
