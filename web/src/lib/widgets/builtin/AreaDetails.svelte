<script lang="ts">
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { appIcons, iconPath } from '$lib/icons';
  import type { BoundCapability, WidgetHost } from '../contract';
  import { describe, tileName } from './describe';

  /**
   * The details of a room (shared by the `area` and `room` widgets): the
   * capabilities of the room by device and capability name, each with its
   * state; a tap opens the capability's details overlay.
   */
  let { bound, host, name, onclose }: { bound: BoundCapability[]; host: WidgetHost; name: string; onclose: () => void } = $props();

  // Explicit default order: by device name, then capability name.
  const sorted = $derived(
    [...bound].sort((a, b) => tileName(a).localeCompare(tileName(b), host.locale) || a.cap.id.localeCompare(b.cap.id))
  );

  function details(capId: string) {
    onclose();
    host.openDetails(capId);
  }
</script>

<Dialog title={host.t('widgets.area.list_title', { name })} oncancel={onclose} wide closable>
  <ul class="caps">
    {#each sorted as b (b.cap.id)}
      {@const s = host.state(b.cap.id)}
      <li>
        <button type="button" onclick={() => details(b.cap.id)}>
          <Icon path={iconPath(null, b.cap.display_type)} size="1.2em" />
          <span class="name">{tileName(b)}</span>
          <span class="meta">
            {#if s?.availability === 'unavailable'}<Icon path={appIcons.unavailable} size="1em" />{host.t('tile.unavailable')}{:else if s}{describe(b.cap, s, host.t).text}{/if}
          </span>
        </button>
      </li>
    {/each}
  </ul>
</Dialog>

<style>
  .caps {
    margin: 0;
    padding: 0;
    list-style: none;
    display: grid;
    gap: var(--space-1);
  }
  .caps button {
    width: 100%;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    text-align: left;
  }
  .name {
    flex: 1;
    min-width: 0;
  }
</style>
