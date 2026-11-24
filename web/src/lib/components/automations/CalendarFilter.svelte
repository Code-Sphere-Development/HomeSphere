<script lang="ts">
  import { t } from '$lib/i18n';
  import { issueMessage, issuesAt, missingIds, str, strings, type Node } from '$lib/automations';
  import Field from './Field.svelte';
  import { getEnv } from './env.svelte';

  /**
   * The filters shared by the calendar trigger and condition: the calendars
   * (none chosen: all the rule's owner may see) and a part of the title
   * (case-insensitive). The calendars are listed by name.
   */
  let { node = $bindable(), path }: { node: Node; path: string } = $props();

  const env = getEnv();
  const at = (f: string) => issuesAt(env.issues, path, f);
  const idIssues = $derived(env.issues.filter((i) => i.path === `${path}.calendar_ids` || i.path.startsWith(`${path}.calendar_ids[`)));
  const chosen = $derived(strings(node, 'calendar_ids'));
  const unknown = $derived(missingIds(chosen, env.calendars));

  function toggle(id: string, on: boolean) {
    const ids = chosen.filter((x) => x !== id);
    if (on) ids.push(id);
    // keep the order of the list (by name), unknown ids last
    const order = env.calendars.map((c) => c.id);
    ids.sort((a, b) => (order.indexOf(a) + 1 || 1e9) - (order.indexOf(b) + 1 || 1e9));
    if (ids.length) node.calendar_ids = ids;
    else delete node.calendar_ids;
  }
  function setMatch(v: string) {
    if (v) node.match = v;
    else delete node.match;
  }
</script>

<fieldset class="choices">
  <legend>{t('automations.fields.calendar_ids')}</legend>
  {#each env.calendars as c (c.id)}
    <label><input type="checkbox" checked={chosen.includes(c.id)} onchange={(e) => toggle(c.id, e.currentTarget.checked)} /> {c.name}</label>
  {/each}
  {#each unknown as id (id)}
    <label><input type="checkbox" checked onchange={(e) => toggle(id, e.currentTarget.checked)} /> {t('automations.unknown_option', { id })}</label>
  {/each}
  {#if env.calendars.length === 0 && unknown.length === 0}<span class="meta">{t('automations.calendar_none')}</span>{/if}
</fieldset>
{#each idIssues as i (i.path + i.code)}<span class="error" role="alert">{issueMessage(i)}</span>{/each}
<Field label={t('automations.fields.match')} hint={t('automations.match_hint')} issues={at('match')}>
  <input value={str(node, 'match')} oninput={(e) => setMatch(e.currentTarget.value)} autocomplete="off" maxlength="200" />
</Field>
