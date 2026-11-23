<script lang="ts">
  import { floorLabel, groupByFloor, type Floor, type FloorArea } from '$lib/floors';

  /**
   * The <option>s of a room picker (inside a <select>), grouped by floor in
   * the order of the core; without any floor a plain list. prefix goes
   * before each value ("area:" for a target list), label before each name.
   */
  let { areas, floors, prefix = '', label = '' }: { areas: FloorArea[]; floors: Floor[]; prefix?: string; label?: string } = $props();

  const groups = $derived(groupByFloor(areas, floors));
  const plain = $derived(groups.every((g) => g.floor === null));
</script>

{#if plain}
  {#each groups[0]?.areas ?? [] as a (a.id)}<option value={prefix + a.id}>{label}{a.name}</option>{/each}
{:else}
  {#each groups as g (g.floor?.id ?? '')}
    <optgroup label={floorLabel(g.floor)}>
      {#each g.areas as a (a.id)}<option value={prefix + a.id}>{label}{a.name}</option>{/each}
    </optgroup>
  {/each}
{/if}
