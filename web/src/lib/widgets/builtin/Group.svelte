<script lang="ts">
  import type { WidgetProps } from '../contract';
  import Tile from './Tile.svelte';

  /** `group`: a group device — "3 von 5 an", tap switches all (on when none is on, else off). */
  let props: WidgetProps = $props();
</script>

<Tile {...props} group />
