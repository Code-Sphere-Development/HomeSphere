<script lang="ts">
  import { t } from '$lib/i18n';
  import type { AppStatus } from '$lib/apps';

  /** The health of an app: up green, down red, unknown grey (text for screen readers). */
  let { status }: { status: AppStatus } = $props();
  const key = $derived(status === 'up' || status === 'down' ? status : 'unknown');
</script>

<span class="dot {key}" role="img" aria-label={t(`apps.status_${key}`)}></span>

<style>
  .dot {
    flex: none;
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--color-text-muted);
  }
  .up {
    background: var(--color-ok);
  }
  .down {
    background: var(--color-problem);
  }
</style>
