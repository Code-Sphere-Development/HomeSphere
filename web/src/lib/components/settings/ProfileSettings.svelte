<script lang="ts">
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { setLocale, t } from '$lib/i18n';
  import { app, reloadMe } from '$lib/stores/app';
  import { refresh } from '$lib/stores/session';
  import { THEMES, type Theme } from '$lib/theme/theme';

  let displayName = $state($app.me?.display_name ?? '');
  let email = $state($app.me?.email ?? '');
  let lang = $state($app.me?.locale === 'en' ? 'en' : 'de');
  let theme = $state<Theme>($app.me?.user_theme ?? 'auto');
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    saved = false;
    try {
      await request('PATCH', '/me', { display_name: displayName.trim(), email: email.trim(), locale: lang, theme });
      setLocale(lang);
      await Promise.all([reloadMe(), refresh()]);
      saved = true;
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={save}>
  <p class="meta">{t('settings.username')}: {$app.me?.username}</p>
  <div class="field-grid">
    <label class="field">
      <span>{t('common.display_name')}</span>
      <input bind:value={displayName} required maxlength="100" autocomplete="name" />
    </label>
    <label class="field">
      <span>{t('common.email')}</span>
      <input type="email" bind:value={email} maxlength="254" autocomplete="email" />
      <small class="meta">{t('common.email_hint')}</small>
    </label>
    <label class="field">
      <span>{t('common.language')}</span>
      <select bind:value={lang}>
        <option value="de">Deutsch</option>
        <option value="en">English</option>
      </select>
    </label>
    <label class="field">
      <span>{t('settings.theme')}</span>
      <select bind:value={theme}>
        {#each THEMES as th (th)}<option value={th}>{t(`settings.theme_${th}`)}</option>{/each}
      </select>
    </label>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <div class="actions"><button type="submit" disabled={busy}>{t('common.save')}</button></div>
</form>
