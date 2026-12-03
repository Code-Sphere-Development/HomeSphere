<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';

  /** Old address: the plugins on the Installiert tab of the Marktplatz. (The settings of a plugin stay at /admin/plugins/<id>.) */
  onMount(() => void goto('/admin/marktplatz/installiert?type=plugin', { replace: true }));
</script>
