<script lang="ts">
  import { t } from '$lib/i18n';
  import { PLACEHOLDERS } from '$lib/automations';

  /**
   * The placeholders of a message text (notification, MQTT payload): a list
   * with what each stands for; a button inserts one into the text.
   */
  let { oninsert }: { oninsert: (placeholder: string) => void } = $props();
</script>

<details class="ae-adv" data-testid="placeholders">
  <summary>{t('automations.placeholders')}</summary>
  <p class="meta">{t('automations.placeholders_hint')}</p>
  <ul class="ae-placeholders">
    {#each PLACEHOLDERS as p (p)}
      <li>
        <button type="button" class="secondary" onclick={() => oninsert(`{${p}}`)} aria-label={t('automations.placeholder_insert', { name: `{${p}}` })}><code>{`{${p}}`}</code></button>
        {t(`automations.placeholder.${p}`)}
      </li>
    {/each}
    <li><code>{'{state:<' + t('automations.placeholder_state_id') + '>}'}</code> {t('automations.placeholder.state')}</li>
  </ul>
</details>
