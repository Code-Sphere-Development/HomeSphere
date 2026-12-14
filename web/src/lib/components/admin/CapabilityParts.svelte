<script lang="ts">
  import { capParts } from '$lib/admin/capParts';
  import type { AdminCapability } from '$lib/admin/types';
  import type { Capability } from '$lib/devices';
  import CapabilityRow from './CapabilityRow.svelte';

  /**
   * A capability with parts (a light, a media player) as several slim rows of its own box: on/off,
   * brightness, colour temperature, colour, only what the device offers commands for. Each
   * row is a CapabilityControl for one part, so confirmation, PIN, errors and
   * status stay with it. Statistics and settings sit only on the first row, the
   * others keep the column with invisible placeholders. Without the viewer's
   * form, or without any part, it is the plain row.
   */
  let {
    cap,
    view,
    isGroup = false,
    prefix,
    onsettings,
    onstats
  }: {
    cap: AdminCapability;
    view?: Capability;
    isGroup?: boolean;
    /** Several lights in one box: their name in front of each row's name. */
    prefix?: string;
    onsettings: () => void;
    onstats?: () => void;
  } = $props();

  // The offered commands decide which rows exist, never a currently reported value.
  const parts = $derived(view ? capParts(cap.type, view.commands ?? [], view.attributes) : []);
</script>

{#if parts.length === 0}
  <CapabilityRow {cap} {view} {isGroup} {onsettings} {onstats} />
{:else}
  {#each parts as part, i (part)}
    <CapabilityRow {cap} {view} {isGroup} {part} {prefix} tools={i === 0} {onsettings} {onstats} />
  {/each}
{/if}
