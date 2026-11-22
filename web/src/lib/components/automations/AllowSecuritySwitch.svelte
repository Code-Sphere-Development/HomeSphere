<script lang="ts">
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { t } from '$lib/i18n';
  import ConfirmHost from '../admin/ConfirmHost.svelte';

  /**
   * "May control security-relevant devices": only administrators get to see it
   * (the page renders it for them), and switching it on needs a confirmation:
   * the rule may then operate locks and alarm systems without anyone confirming.
   * Switching it off needs none.
   */
  let { checked = false, onchange }: { checked?: boolean; onchange: (on: boolean) => void } = $props();

  const confirm = new Confirmer();

  function toggle(e: Event) {
    const box = e.currentTarget as HTMLInputElement;
    if (!box.checked) return onchange(false);
    box.checked = false; // stays off until confirmed
    confirm.ask(t('automations.allow_security_confirm'), () => onchange(true), t('automations.allow_security_enable'));
  }
</script>

<div class="security">
  <label class="field inline">
    <input type="checkbox" {checked} onchange={toggle} />
    <span>{t('automations.fields.allow_security')}</span>
  </label>
  <p class="meta">{t('automations.allow_security_hint')}</p>
</div>
<ConfirmHost c={confirm} />

<style>
  .security {
    border: 1px solid var(--color-warn);
    border-radius: var(--radius-m);
    padding: var(--space-2) var(--space-3);
  }
</style>
