<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old address (before "Marktplatz" had tabs): the Entdecken tab, with its filter (?type=…). */
  onMount(() => void goto(`/admin/marktplatz/entdecken${window.location.search}`, { replace: true }));
</script>
