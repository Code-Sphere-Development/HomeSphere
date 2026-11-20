<script lang="ts">
  import { goto } from '$app/navigation';
  import { t } from '$lib/i18n';
  import { startPath } from '$lib/nav';
  import { app } from '$lib/stores/app';

  // "/" opens the start dashboard of this client (else the first one, else the device list).
  $effect(() => {
    if ($app.navigation) void goto(startPath($app.navigation), { replaceState: true });
  });
</script>

<p class="meta">{t('common.loading')}</p>
