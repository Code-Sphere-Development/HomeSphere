<script lang="ts">
  import { isUnofficial, originNote, originText, type Origin } from '$lib/origin';
  import Badge from './Badge.svelte';

  /**
   * The badge of a package's origin (Eingebaut, Offiziell, Community, Nicht
   * geprüft, Manuell hochgeladen). With `note`, an unofficial package also
   * shows the short warning below.
   */
  let { origin, type, note = true }: { origin: Origin; type: 'plugin' | 'widget' | 'app'; note?: boolean } = $props();
  const tone = $derived(origin.kind === 'official' ? 'ok' : origin.kind === 'github' ? 'warn' : 'neutral');
</script>

<span class="origin" data-origin={origin.kind}>
  <Badge text={originText(origin)} {tone} />
  {#if note && isUnofficial(origin)}<span class="meta note">{originNote(origin, type)}</span>{/if}
</span>

<style>
  .origin {
    display: inline-flex;
    flex-direction: column;
    align-items: flex-start;
    gap: var(--space-1);
  }
  .note {
    font-size: var(--font-size-xs);
    max-width: 22rem;
  }
</style>
