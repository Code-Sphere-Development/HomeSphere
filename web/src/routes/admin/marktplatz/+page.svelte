<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** The Marktplatz opens on its Entdecken tab. */
  onMount(() => void goto('/admin/marktplatz/entdecken', { replace: true }));
</script>
