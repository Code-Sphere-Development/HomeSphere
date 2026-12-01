<script lang="ts">
  import { t } from '$lib/i18n';
  import { accessSubjectName, effectiveRule, type AccessEntry } from '$lib/admin/access';
  import type { AdminUser, Role } from '$lib/admin/types';

  /**
   * The access list of a dashboard or app: entries with a decision, a subject
   * picker and Save. A user entry beats role entries (shown in the hint).
   * It edits a copy; onsave gets the new list.
   */
  let {
    entries: initial,
    users,
    roles,
    onsave,
    oncancel,
    busy = false,
    error = '',
    openToAll = false
  }: {
    entries: AccessEntry[];
    users: AdminUser[];
    roles: Role[];
    onsave: (entries: AccessEntry[]) => void;
    oncancel?: () => void;
    busy?: boolean;
    error?: string;
    /** A default dashboard: open to every signed-in user unless the list says otherwise. */
    openToAll?: boolean;
  } = $props();

  // svelte-ignore state_referenced_locally
  let entries = $state<AccessEntry[]>(initial.map((e) => ({ ...e })));
  let subject = $state('');
  let allowed = $state(true);

  const name = (e: AccessEntry) => accessSubjectName(e, users, roles);
  const byName = (a: string, b: string) => a.localeCompare(b, undefined, { sensitivity: 'base' });
  const keyOf = (e: AccessEntry) => `${e.user_id ?? ''}/${e.role_id ?? ''}`;
  // Shown users first, then roles, each by name (the saved list keeps its order).
  const sorted = $derived(
    [...entries].sort((a, b) => {
      const ra = a.user_id ? 0 : 1;
      const rb = b.user_id ? 0 : 1;
      return ra - rb || byName(name(a), name(b)) || byName(keyOf(a), keyOf(b));
    })
  );
  const sortedUsers = $derived([...users].sort((a, b) => byName(a.display_name, b.display_name) || byName(a.id, b.id)));
  const sortedRoles = $derived([...roles].sort((a, b) => byName(a.name, b.name) || byName(a.id, b.id)));

  function addEntry() {
    if (!subject) return;
    const [kind, id] = subject.split(':');
    const entry: AccessEntry = kind === 'user' ? { user_id: id, allowed } : { role_id: id, allowed };
    const same = (x: AccessEntry) => x.user_id === entry.user_id && x.role_id === entry.role_id;
    entries = [...entries.filter((x) => !same(x)), entry];
    subject = '';
  }

  function submit(e: Event) {
    e.preventDefault();
    onsave(entries);
  }
</script>

<form onsubmit={submit}>
  <p class="meta">{openToAll ? t('admin.dashboards.access_hint_open') : t('admin.dashboards.access_hint')}</p>
  <p class="rule"><strong>{t('admin.dashboards.rule_title')}</strong> {effectiveRule(entries, users, roles, openToAll)}</p>
  <ul class="entries">
    {#each sorted as e (keyOf(e))}
      <li class="row">
        <span>{name(e)}</span>
        <strong>{e.allowed ? t('admin.dashboards.allowed') : t('admin.dashboards.denied')}</strong>
        <button type="button" class="secondary" onclick={() => (entries = entries.filter((x) => keyOf(x) !== keyOf(e)))}>{t('admin.delete')}</button>
      </li>
    {/each}
  </ul>
  <div class="row">
    <label class="field">
      <span>{t('admin.grants.subject')}</span>
      <select bind:value={subject}>
        <option value=""></option>
        {#each sortedUsers as u (u.id)}<option value={`user:${u.id}`}>{u.display_name}</option>{/each}
        {#each sortedRoles as r (r.id)}<option value={`role:${r.id}`}>{t('admin.effective.role', { name: r.name })}</option>{/each}
      </select>
    </label>
    <label class="field">
      <span>{t('admin.dashboards.decision')}</span>
      <select bind:value={allowed}>
        <option value={true}>{t('admin.dashboards.allowed')}</option>
        <option value={false}>{t('admin.dashboards.denied')}</option>
      </select>
    </label>
    <button type="button" class="secondary" onclick={addEntry}>{t('admin.add')}</button>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <div class="actions">
    <button type="button" class="secondary" onclick={() => oncancel?.()}>{t('common.cancel')}</button>
    <button type="submit" disabled={busy}>{t('common.save')}</button>
  </div>
</form>

<style>
  .rule {
    margin: var(--space-2, 0.5rem) 0;
  }
  .entries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.3rem;
  }
</style>
