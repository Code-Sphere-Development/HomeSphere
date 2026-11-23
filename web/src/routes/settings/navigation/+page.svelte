<script lang="ts">
  import { t } from '$lib/i18n';
  import NavigationSettings from '$lib/components/settings/NavigationSettings.svelte';
</script>

<svelte:head><title>{t('hub.items.navigation')}</title></svelte:head>

<h1 class="page-title">{t('hub.items.navigation')}</h1>
<div class="settings-page"><section class="wide"><NavigationSettings /></section></div>
