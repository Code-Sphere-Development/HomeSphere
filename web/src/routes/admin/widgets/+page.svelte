<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old address: the widget packages on the Installiert tab of the Marktplatz. */
  onMount(() => void goto('/admin/marktplatz/installiert?type=widget', { replace: true }));
</script>
