<script lang="ts">
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { fromLocalInput, label, toLocalInput } from '$lib/admin/format';
  import type { AdminArea, AdminDevice, AdminUser, Grant, Role } from '$lib/admin/types';
  import type { Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { displayName } from '$lib/text';

  /**
   * Create or edit a grant (Freigaben, a role's or a user's page). grant:
   * the one to edit (only level and period change), else a new one.
   * subject: fixed for a new grant (the role or user of the page), else
   * chosen in the dialog.
   */
  let {
    grant = null,
    subject = null,
    users,
    roles,
    areas,
    floors,
    devices,
    onsaved,
    oncancel
  }: {
    grant?: Grant | null;
    subject?: { kind: 'user' | 'role'; id: string } | null;
    users: AdminUser[];
    roles: Role[];
    areas: AdminArea[];
    floors: Floor[];
    devices: AdminDevice[];
    onsaved: () => void | Promise<void>;
    oncancel: () => void;
  } = $props();

  const act = new Act();
  // svelte-ignore state_referenced_locally
  const g = grant;
  // svelte-ignore state_referenced_locally
  const fixed = subject;
  const f = $state({
    subjectKind: (g ? (g.role_id ? 'role' : 'user') : (fixed?.kind ?? 'user')) as 'user' | 'role',
    subjectId: g ? (g.role_id ?? g.user_id ?? '') : (fixed?.id ?? ''),
    targetKind: (g?.target_kind ?? 'all') as Grant['target_kind'],
    targetId: g?.target_id ?? '',
    level: (g?.level ?? 'view') as Grant['level'],
    from: toLocalInput(g?.valid_from),
    until: toLocalInput(g?.valid_until)
  });

  const nonGroups = $derived(devices.filter((d) => !d.is_group));
  const caps = $derived(nonGroups.flatMap((d) => d.capabilities.map((c) => ({ id: c.id, text: `${displayName(d.name)} / ${c.name}` }))));

  async function save(e: Event) {
    e.preventDefault();
    const from = fromLocalInput(f.from);
    const until = fromLocalInput(f.until);
    if (from && until && new Date(until) <= new Date(from)) {
      act.error = t('admin.grants.bad_period');
      return;
    }
    const ok = await act.run(() =>
      g
        ? request('PATCH', `/admin/grants/${encodeURIComponent(g.id)}`, { level: f.level, valid_from: from, valid_until: until })
        : request('POST', '/admin/grants', {
            ...(f.subjectKind === 'user' ? { user_id: f.subjectId } : { role_id: f.subjectId }),
            target_kind: f.targetKind,
            target_id: f.targetKind === 'all' ? '' : f.targetId,
            level: f.level,
            valid_from: from,
            valid_until: until
          })
    );
    if (ok) await onsaved();
  }
</script>

<Dialog title={g ? t('admin.grants.edit') : t('admin.grants.create')} {oncancel}>
  <form onsubmit={save}>
    {#if !g}
      {#if !fixed}
        <fieldset class="choices">
          <legend>{t('admin.grants.subject')}</legend>
          <label><input type="radio" bind:group={f.subjectKind} value="user" onchange={() => (f.subjectId = '')} /> {t('admin.grants.subject_user')}</label>
          <label><input type="radio" bind:group={f.subjectKind} value="role" onchange={() => (f.subjectId = '')} /> {t('admin.grants.subject_role')}</label>
        </fieldset>
        <label class="field">
          <span>{f.subjectKind === 'user' ? t('admin.grants.subject_user') : t('admin.grants.subject_role')}</span>
          <select bind:value={f.subjectId} required>
            <option value="" disabled></option>
            {#if f.subjectKind === 'user'}
              {#each users as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
            {:else}
              {#each roles as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
            {/if}
          </select>
        </label>
      {/if}
      <label class="field">
        <span>{t('admin.grants.target_kind')}</span>
        <select bind:value={f.targetKind} onchange={() => (f.targetId = '')}>
          {#each ['all', 'area', 'device', 'capability'] as k (k)}<option value={k}>{label('admin.grants.targets', k)}</option>{/each}
        </select>
      </label>
      {#if f.targetKind !== 'all'}
        <label class="field">
          <span>{t('admin.grants.target')}</span>
          <select bind:value={f.targetId} required>
            <option value="" disabled></option>
            {#if f.targetKind === 'area'}
              <AreaOptions {areas} {floors} />
            {:else if f.targetKind === 'device'}
              {#each nonGroups as d (d.id)}<option value={d.id}>{displayName(d.name)}</option>{/each}
            {:else}
              {#each caps as c (c.id)}<option value={c.id}>{c.text}</option>{/each}
            {/if}
          </select>
        </label>
      {/if}
    {/if}
    <label class="field">
      <span>{t('admin.grants.level')}</span>
      <select bind:value={f.level}>
        {#each ['none', 'view', 'control'] as l (l)}<option value={l}>{label('admin.grants.levels', l)}</option>{/each}
      </select>
    </label>
    <label class="field"><span>{t('admin.grants.valid_from')}</span><input type="datetime-local" bind:value={f.from} /></label>
    <label class="field"><span>{t('admin.grants.valid_until')}</span><input type="datetime-local" bind:value={f.until} /></label>
    {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
      <button type="submit" disabled={act.busy}>{t('common.save')}</button>
    </div>
  </form>
</Dialog>
