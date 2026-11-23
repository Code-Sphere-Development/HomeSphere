<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old bookmark (before "Geräte & Dienste"): its Geräte tab. */
  onMount(() => void goto('/admin/devices', { replaceState: true }));
</script>
