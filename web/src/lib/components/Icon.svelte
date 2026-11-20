<script lang="ts">
  /** An SVG path icon (see $lib/icons). Decorative unless it has a label. */
  let { path, label = '', size = '1.4em' }: { path: string; label?: string; size?: string } = $props();
</script>

<svg
  viewBox="0 0 24 24"
  width={size}
  height={size}
  aria-hidden={label ? undefined : 'true'}
  role={label ? 'img' : undefined}
  aria-label={label || undefined}
  focusable="false"
>
  <path d={path} fill="currentColor" />
</svg>

<style>
  svg {
    flex: none;
    vertical-align: middle;
  }
</style>
