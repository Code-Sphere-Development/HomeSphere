<script lang="ts">
  import { t } from '$lib/i18n';
  import type { PackageStatus } from '$lib/market';
  import Badge from './Badge.svelte';

  /** The status of a package: Installiert, Update, Nicht kompatibel or Fehlgeschlagen (nothing for an installable one). */
  let { status }: { status: PackageStatus } = $props();
  const TONES = { installed: 'ok', update: 'accent', incompatible: 'warn', failed: 'problem' } as const;
</script>

{#if status}<Badge text={t(`market.status.${status}`)} tone={TONES[status]} />{/if}
