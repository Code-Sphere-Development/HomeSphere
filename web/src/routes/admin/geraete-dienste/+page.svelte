<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { ADMIN_AREAS } from '$lib/admin/sections';

  /** "Geräte & Dienste" itself: opens its default tab (Integrationen). */
  onMount(() => void goto(ADMIN_AREAS.find((a) => a.id === 'devices')!.defaultTab!, { replace: true }));
</script>
