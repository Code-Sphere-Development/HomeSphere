<script lang="ts">
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  let { cap, disabled, run, commands, compact = false }: ControlProps = $props();
</script>

{#if commands.includes('press')}
<div class="row">
  <button
    type="button"
    class:compact-button={compact}
    aria-label={compact ? `${t('commands.press')}: ${cap.name}` : undefined}
    {disabled}
    onclick={() => run('press')}>{t('commands.press')}</button>
</div>
{/if}

<style>
  /* Device page row: a small button. */
  .compact-button {
    min-height: 0;
    padding: var(--space-1) var(--space-3);
    font-size: var(--font-size-s);
  }
</style>
