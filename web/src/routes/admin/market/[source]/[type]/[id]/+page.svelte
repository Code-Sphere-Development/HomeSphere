<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  /** Old address of a package page: the same page below Entdecken. */
  onMount(() => {
    const p = page.params;
    void goto(`/admin/marktplatz/entdecken/${encodeURIComponent(p.source ?? '')}/${encodeURIComponent(p.type ?? '')}/${encodeURIComponent(p.id ?? '')}`, { replace: true });
  });
</script>
