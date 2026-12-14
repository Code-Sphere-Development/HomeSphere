<script lang="ts">
  import { coverCommandLabel, coverWord } from '$lib/coverKinds';
  import { num } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run }: ControlProps = $props();

  const position = $derived(num(current.reported, 'position'));
</script>

<div class="row">
  {#each ['open', 'stop', 'close'].filter((c) => commands.includes(c)) as c (c)}
    <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{coverCommandLabel(t, cap.display_type, c)}</button>
  {/each}
</div>
{#if commands.includes('set_position')}
<label class="field">
  <span>{coverWord(t, cap.display_type, 'position')}{position !== undefined ? `: ${position} %` : ''}</span>
  <input
    type="range"
    min="0"
    max="100"
    step="1"
    value={position ?? 0}
    {disabled}
    onchange={(e) => run('set_position', { value: Number(e.currentTarget.value) })}
  />
</label>
{/if}
