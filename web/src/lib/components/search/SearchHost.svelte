<script lang="ts">
  import { onDestroy } from 'svelte';
  import { locale } from '$lib/i18n';
  import { insideDialogField, isSearchShortcut } from '$lib/search';
  import { clearSourceCache, staticItems } from '$lib/searchSources';
  import { app } from '$lib/stores/app';
  import { searchOpen } from '$lib/stores/search';
  import SearchDialog from './SearchDialog.svelte';

  /**
   * The global search of the shell (not rendered in kiosk mode, nor outside
   * the app): listens for ⌘K / Ctrl+K and shows the dialog while `searchOpen`.
   * The shortcut stays out of the way of a text field in another dialog.
   */
  const isAdmin = $derived(!!$app.me?.is_admin);
  const fixed = $derived.by(() => {
    void $locale;
    return staticItems($app.navigation, $app.plugins, $locale, isAdmin);
  });

  // The loaded lists (devices, rooms, automations) belong to one admin session:
  // gone with the sign-out (the shell unmounts), a lost right or another user.
  $effect(() => {
    void $app.me?.id;
    if (!isAdmin) clearSourceCache();
  });
  onDestroy(clearSourceCache);

  function onkeydown(e: KeyboardEvent) {
    if (!isSearchShortcut(e) || e.defaultPrevented) return;
    if ($searchOpen) {
      e.preventDefault();
      return;
    }
    if (insideDialogField(e.target)) return;
    e.preventDefault();
    searchOpen.set(true);
  }
</script>

<svelte:window {onkeydown} />

{#if $searchOpen}
  <SearchDialog {fixed} user={$app.me?.id ?? ''} {isAdmin} onclose={() => searchOpen.set(false)} />
{/if}
