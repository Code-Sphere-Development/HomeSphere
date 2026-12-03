<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old address: the Installiert tab of the Marktplatz. */
  onMount(() => void goto('/admin/marktplatz/installiert', { replace: true }));
</script>
