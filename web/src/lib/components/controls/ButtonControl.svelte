<script lang="ts">
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { disabled, run, commands }: ControlProps = $props();
</script>

{#if commands.includes('press')}
<div class="row">
  <button type="button" {disabled} onclick={() => run('press')}>{t('commands.press')}</button>
</div>
{/if}
