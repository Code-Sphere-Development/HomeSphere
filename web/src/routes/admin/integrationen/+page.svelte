<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old bookmark (before "Geräte & Dienste"): its Integrationen tab. */
  onMount(() => void goto('/admin/geraete-dienste/integrationen', { replaceState: true }));
</script>
