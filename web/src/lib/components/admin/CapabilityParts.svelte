<script lang="ts">
  import { capParts } from '$lib/admin/capParts';
  import type { AdminCapability } from '$lib/admin/types';
  import { currentState, type Capability } from '$lib/devices';
  import { states } from '$lib/ws';
  import CapabilityRow from './CapabilityRow.svelte';

  /**
   * A capability with parts (a light) as several slim rows of its own box: on/off,
   * brightness, colour temperature, colour, only what the device offers. Each
   * row is a CapabilityControl for one part, so confirmation, PIN, errors and
   * status stay with it. Statistics and settings sit only on the first row, the
   * others keep the column with invisible placeholders. Without the viewer's
   * form, or without any part, it is the plain row.
   */
  let {
    cap,
    view,
    isGroup = false,
    onsettings,
    onstats
  }: { cap: AdminCapability; view?: Capability; isGroup?: boolean; onsettings: () => void; onstats?: () => void } = $props();

  const parts = $derived(
    view ? capParts(cap.type, view.commands ?? [], currentState(view, $states.get(view.id)).reported, isGroup) : []
  );
</script>

{#if parts.length === 0}
  <CapabilityRow {cap} {view} {isGroup} {onsettings} {onstats} />
{:else}
  {#each parts as part, i (part)}
    <CapabilityRow {cap} {view} {isGroup} {part} tools={i === 0} {onsettings} {onstats} />
  {/each}
{/if}
