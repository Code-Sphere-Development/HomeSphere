<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { current, disabled, commands, run }: ControlProps = $props();
  const raw = $derived(str(current.reported, 'state'));
</script>

{#if raw}<p class="value">{raw}</p>{/if}
<div class="row">
  {#each commands as c (c)}
    <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{t(`commands.${c}`)}</button>
  {/each}
</div>
