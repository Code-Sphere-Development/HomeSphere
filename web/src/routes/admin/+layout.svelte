<script lang="ts">
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { app } from '$lib/stores/app';

  let { children }: { children: Snippet } = $props();

  // Client-side guard only; the core refuses every /admin call of non-admins.
  const isAdmin = $derived(!!$app.me?.is_admin);
  $effect(() => {
    if (!isAdmin) void goto('/', { replaceState: true });
  });
</script>

<!-- The back link to the parent list comes from the shell (+layout, admin-nav.ts), as for the device list and plugin pages. -->
{#if isAdmin}
  {@render children()}
{/if}
