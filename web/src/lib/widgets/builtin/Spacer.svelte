<script lang="ts">
  import type { WidgetProps } from '../contract';

  /** `spacer`: empty space in the grid. */
  let _props: WidgetProps = $props();
</script>

<div class="spacer" aria-hidden="true"></div>

<style>
  .spacer {
    height: 100%;
  }
</style>
