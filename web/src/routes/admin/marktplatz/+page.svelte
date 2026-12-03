<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** The Marktplatz opens on its Installiert tab. */
  onMount(() => void goto('/admin/marktplatz/installiert', { replace: true }));
</script>
