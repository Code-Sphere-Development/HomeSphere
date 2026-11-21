<script lang="ts">
  import { locale, setLocale, t } from '$lib/i18n';
</script>

<label class="lang">
  <span>{t('common.language')}</span>
  <select value={$locale} onchange={(e) => setLocale(e.currentTarget.value)}>
    <option value="de">Deutsch</option>
    <option value="en">English</option>
  </select>
</label>

<style>
  .lang {
    display: flex;
    gap: 0.5rem;
    align-items: center;
    justify-content: flex-end;
    font-size: 0.85rem;
    color: var(--color-text-muted);
  }
</style>
