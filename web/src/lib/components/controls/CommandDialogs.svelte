<script lang="ts">
  import { t } from '$lib/i18n';
  import type { CommandFlow } from './command-flow.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import PinDialog from './PinDialog.svelte';

  /** The confirmation and PIN dialogs of a command flow. */
  let { flow, name }: { flow: CommandFlow; name: string } = $props();
</script>

{#if flow.confirmReq}
  <ConfirmDialog
    message={t('controls.confirm_message', { name, command: t(`commands.${flow.confirmReq.name}`) })}
    onconfirm={() => flow.confirm()}
    oncancel={() => flow.cancelConfirm()}
  />
{/if}
{#if flow.pinReq}
  <PinDialog error={flow.pinError} busy={flow.busy} onsubmit={(pin) => flow.submitPin(pin)} oncancel={() => flow.cancelPin()} />
{/if}
