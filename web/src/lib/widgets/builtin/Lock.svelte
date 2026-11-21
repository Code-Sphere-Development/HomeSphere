<script lang="ts">
  import type { WidgetProps } from '../contract';
  import Tile from './Tile.svelte';

  /**
   * `lock`: "Verriegelt" / "Entriegelt" with a closed or open lock symbol
   * (open = filled tile). A tap never acts directly: the command path asks
   * for confirmation (and the PIN, if required) first.
   */
  let props: WidgetProps = $props();
</script>

<Tile {...props} />
