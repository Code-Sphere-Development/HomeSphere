<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old address: the Quellen tab of the Marktplatz. */
  onMount(() => void goto('/admin/marktplatz/quellen', { replace: true }));
</script>
