<script lang="ts">
  import type { AdminDevice, AdminUser, ReducedAccess } from '$lib/admin/types';
  import { label } from '$lib/admin/format';
  import { t } from '$lib/i18n';
  import { displayName } from '$lib/text';

  /**
   * After a merge: who lost access (MergeResult.ReducedAccess), shown
   * prominently with a link to each user's effective rights.
   */
  let { reduced, users, devices }: { reduced: ReducedAccess[]; users: AdminUser[]; devices: AdminDevice[] } = $props();

  const caps = $derived(devices.flatMap((d) => d.capabilities.map((c) => ({ id: c.id, text: `${displayName(d.name)} / ${c.name}` }))));
  const byUser = $derived.by(() => {
    const m = new Map<string, ReducedAccess[]>();
    for (const r of reduced) m.set(r.user_id, [...(m.get(r.user_id) ?? []), r]);
    return [...m.entries()].map(([id, list]) => ({
      id,
      name: users.find((u) => u.id === id)?.display_name ?? id,
      list
    }));
  });
</script>

{#if reduced.length > 0}
  <section class="alert" role="alert" aria-labelledby="ra-title">
    <h2 id="ra-title">{t('admin.merge.reduced_title')}</h2>
    <ul>
      {#each byUser as u (u.id)}
        <li>
          <strong>{u.name}</strong>
          <a href={`/admin/users/${encodeURIComponent(u.id)}/effective`}>{t('admin.users.effective')}</a>
          <ul>
            {#each u.list as r (r.capability_id)}
              <li>
                {caps.find((c) => c.id === r.capability_id)?.text ?? r.capability_id}:
                {label('admin.grants.levels', r.before)} → {label('admin.grants.levels', r.after)}
              </li>
            {/each}
          </ul>
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .alert {
    border: 2px solid var(--color-warn);
    border-radius: 0.7rem;
    padding: 0.7rem 1rem;
    margin: 0.8rem 0;
  }
  h2 {
    margin: 0 0 0.4rem;
    font-size: 1.05rem;
    color: var(--color-warn);
  }
</style>
