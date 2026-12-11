<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { vacuumStateText } from '$lib/widgets/builtin/describe';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run }: ControlProps = $props();
  const raw = $derived(str(current.reported, 'state'));
</script>

{#if raw}<p class="value">{vacuumStateText(cap, raw, t)}</p>{/if}
<div class="row">
  {#each commands as c (c)}
    <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{t(`commands.${c}`)}</button>
  {/each}
</div>
