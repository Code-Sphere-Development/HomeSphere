<script lang="ts">
  import { t } from '$lib/i18n';
  import { accessSubjectName, type AccessEntry } from '$lib/admin/access';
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
    error = ''
  }: {
    entries: AccessEntry[];
    users: AdminUser[];
    roles: Role[];
    onsave: (entries: AccessEntry[]) => void;
    oncancel?: () => void;
    busy?: boolean;
    error?: string;
  } = $props();

  // svelte-ignore state_referenced_locally
  let entries = $state<AccessEntry[]>(initial.map((e) => ({ ...e })));
  let subject = $state('');
  let allowed = $state(true);

  const name = (e: AccessEntry) => accessSubjectName(e, users, roles);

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
  <p class="meta">{t('admin.dashboards.access_hint')}</p>
  <ul class="entries">
    {#each entries as e, i (`${e.user_id ?? ''}/${e.role_id ?? ''}`)}
      <li class="row">
        <span>{name(e)}</span>
        <strong>{e.allowed ? t('admin.dashboards.allowed') : t('admin.dashboards.denied')}</strong>
        <button type="button" class="secondary" onclick={() => (entries = entries.filter((_, j) => j !== i))}>{t('admin.delete')}</button>
      </li>
    {/each}
  </ul>
  <div class="row">
    <label class="field">
      <span>{t('admin.grants.subject')}</span>
      <select bind:value={subject}>
        <option value=""></option>
        {#each users as u (u.id)}<option value={`user:${u.id}`}>{u.display_name}</option>{/each}
        {#each roles as r (r.id)}<option value={`role:${r.id}`}>{t('admin.effective.role', { name: r.name })}</option>{/each}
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
  .entries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.3rem;
  }
</style>
