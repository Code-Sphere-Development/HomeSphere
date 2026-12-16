<script lang="ts">
  import { lightLikeGroup } from '$lib/devices';
  import type { WidgetProps } from '../contract';
  import Light from './Light.svelte';
  import Tile from './Tile.svelte';

  /**
   * `group`: a group device — "3 von 5 an", tap switches all (on when none is on, else off).
   * A light group is a light: with two rows the tile has a brightness slider
   * (the details set colour and colour temperature).
   */
  let props: WidgetProps = $props();

  // Also a group typed switch that still dims or colours its lights (mixed members).
  const light = $derived(!!props.bound[0] && lightLikeGroup(props.bound[0].cap));
</script>

{#if light}
  <Light {...props} />
{:else}
  <Tile {...props} group />
{/if}
