<script lang="ts">
  import { t } from '$lib/i18n';
  import { issuesAt, missingIds, strings, type Node } from '$lib/automations';
  import Field from './Field.svelte';
  import { getEnv } from './env.svelte';

  /**
   * The rules a switching node names (the automation action with its
   * on/off/toggle choice, the automation_active condition with its on/off
   * state). A rule never switches itself, so an action does not offer the
   * rule being edited. Rules that are gone stay listed as unknown, so saving
   * does not silently drop them.
   */
  let { node = $bindable(), path, action = false }: { node: Node; path: string; action?: boolean } = $props();

  const env = getEnv();
  const at = (f: string) => issuesAt(env.issues, path, f);
  const picked = $derived(strings(node, 'automation_ids'));
  const choices = $derived(env.automations.filter((a) => !(action && a.id === env.ruleId)));
  const unknown = $derived(env.loaded.automations ? missingIds(picked, choices) : []);
  const verb = $derived(action ? (node.toggle === true ? 'toggle' : node.enabled === true ? 'on' : 'off') : node.enabled === false ? 'off' : 'on');

  function toggleRule(id: string, on: boolean) {
    const ids = picked.filter((x) => x !== id);
    if (on) ids.push(id);
    node.automation_ids = [...choices.filter((a) => ids.includes(a.id)).map((a) => a.id), ...ids.filter((x) => !choices.some((a) => a.id === x))];
  }
  function setVerb(v: string) {
    if (action) {
      if (v === 'toggle') {
        node.toggle = true;
        delete node.enabled;
      } else {
        delete node.toggle;
        node.enabled = v === 'on';
      }
    } else if (v === 'off') node.enabled = false;
    else delete node.enabled;
  }
</script>

<div class="ae-grid">
  <Field label={t(action ? 'automations.fields.enabled' : 'automations.fields.to_cond')} issues={at(action ? 'enabled' : 'toggle')}>
    <select value={verb} onchange={(e) => setVerb(e.currentTarget.value)}>
      {#if action}
        <option value="on">{t('automations.switch_mode.on')}</option>
        <option value="off">{t('automations.switch_mode.off')}</option>
        <option value="toggle">{t('automations.switch_mode.toggle')}</option>
      {:else}
        <option value="on">{t('automations.switch_state.on')}</option>
        <option value="off">{t('automations.switch_state.off')}</option>
      {/if}
    </select>
  </Field>
</div>
<fieldset class="choices">
  <legend>{t('automations.fields.automation_ids')}</legend>
  {#each choices as a (a.id)}
    <label><input type="checkbox" checked={picked.includes(a.id)} onchange={(e) => toggleRule(a.id, e.currentTarget.checked)} /> {a.name}</label>
  {/each}
  {#each unknown as id (id)}
    <label><input type="checkbox" checked onchange={(e) => toggleRule(id, e.currentTarget.checked)} /> {t('automations.unknown_option', { id })}</label>
  {/each}
</fieldset>
{#if choices.length === 0}<p class="meta">{t('automations.no_automations')}</p>{/if}
{#each at('automation_ids') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: t('automations.fields.automation_ids') })}</span>{/each}
