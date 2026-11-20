<script lang="ts">
  import type { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmDialog from '../controls/ConfirmDialog.svelte';

  /** Renders the pending confirmation of a page's Confirmer, if any. */
  let { c }: { c: Confirmer } = $props();
</script>

{#if c.current}
  <ConfirmDialog
    message={c.current.message}
    confirmLabel={c.current.label}
    danger
    onconfirm={() => c.accept()}
    oncancel={() => c.cancel()}
  />
{/if}
