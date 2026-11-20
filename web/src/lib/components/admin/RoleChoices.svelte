<script lang="ts">
  import type { Role } from '$lib/admin/types';
  import { t } from '$lib/i18n';

  /** Checkboxes for a set of role IDs. */
  let { roles, selected = $bindable() }: { roles: Role[]; selected: string[] } = $props();

  function toggle(id: string, on: boolean) {
    selected = on ? [...selected, id] : selected.filter((x) => x !== id);
  }
</script>

<fieldset class="choices">
  <legend>{t('admin.users.roles')}</legend>
  {#each roles as r (r.id)}
    <label>
      <input type="checkbox" checked={selected.includes(r.id)} onchange={(e) => toggle(r.id, e.currentTarget.checked)} />
      {r.name}
    </label>
  {:else}
    <span class="meta">{t('admin.roles.none')}</span>
  {/each}
</fieldset>
