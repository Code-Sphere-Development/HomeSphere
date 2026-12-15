<script lang="ts" module>
  /** What GET /admin/users/{id}/presence returns (the parts the form uses). */
  export interface UserPresence {
    id: string;
    debounce_seconds: number;
    sources: string[];
    auto_sources: string[];
    present: boolean;
    uncertain: boolean;
  }
  /** The editable part of the form. */
  export interface PresenceForm {
    sources: string[]; // the manual ones
    auto: string[]; // the phones: shown, not editable
    minutes: number;
  }

  export const presenceForm = (p: UserPresence): PresenceForm => ({
    sources: p.sources.filter((c) => !p.auto_sources.includes(c)),
    auto: [...p.auto_sources],
    minutes: Math.round(p.debounce_seconds / 60)
  });
</script>

<script lang="ts">
  import { t } from '$lib/i18n';
  import type { AdminDevice } from '$lib/admin/types';
  import { displayName } from '$lib/text';

  let { form = $bindable(), devices }: { form: PresenceForm; devices: AdminDevice[] } = $props();

  // Capabilities that read as presence: binary sensors with a presence-like
  // hint, generic ones (the Home Assistant person / device_tracker states)
  // and the phones. Everything selected stays visible; "all binary sensors"
  // widens the list for sensors without a hint.
  const PRESENCE_HINTS = ['presence', 'occupancy', 'motion'];
  let allSensors = $state(false);
  const listed = $derived(
    devices
      .filter((d) => !d.is_group && !d.sources.some((s) => s.plugin_id === 'helpers'))
      .flatMap((d) =>
        d.capabilities
          .filter((c) => !form.auto.includes(c.id))
          .filter(
            (c) =>
              form.sources.includes(c.id) ||
              c.type === 'generic' ||
              (c.type === 'binary_sensor' && (allSensors || PRESENCE_HINTS.includes(c.display_type)))
          )
          .map((c) => ({ id: c.id, text: `${displayName(d.name)} / ${c.name}` }))
      )
  );
  // Every configured source stays an option, also when its device is
  // filtered out or unknown here (not loaded, removed): the bound select must
  // never drop a source the admin did not deselect.
  const options = $derived(
    [
      ...listed,
      ...form.sources.filter((id) => !listed.some((o) => o.id === id)).map((id) => ({ id, text: nameOf(id) }))
    ].sort((a, b) => a.text.localeCompare(b.text) || a.id.localeCompare(b.id))
  );
  const nameOf = (id: string) => {
    for (const d of devices) {
      const c = d.capabilities.find((x) => x.id === id);
      if (c) return `${displayName(d.name)} / ${c.name}`;
    }
    return id;
  };
  const autoNames = $derived(form.auto.map(nameOf).sort((a, b) => a.localeCompare(b)));
</script>

<fieldset class="presence">
  <legend>{t('admin.users.presence.title')}</legend>
  {#if autoNames.length > 0}
    <p class="meta">{t('admin.users.presence.auto')}: {autoNames.join(', ')}</p>
  {/if}
  <label class="field">
    <span>{t('admin.users.presence.sources')}</span>
    <select multiple size="6" bind:value={form.sources}>
      {#each options as o (o.id)}<option value={o.id}>{o.text}</option>{/each}
    </select>
  </label>
  <p class="meta">{t('admin.users.presence.hint')}</p>
  <label class="field inline"><input type="checkbox" bind:checked={allSensors} /> {t('admin.users.presence.all_sensors')}</label>
  <details>
    <summary>{t('admin.users.presence.advanced')}</summary>
    <label class="field">
      <span>{t('admin.users.presence.debounce')}</span>
      <input type="number" min="0" max="1440" step="1" bind:value={form.minutes} required />
    </label>
    <p class="meta">{t('admin.users.presence.debounce_hint')}</p>
  </details>
</fieldset>

<style>
  .presence {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md, 6px);
    padding: var(--space-3);
    margin: var(--space-3) 0 0;
  }
  legend {
    padding: 0 var(--space-1);
    font-weight: 600;
  }
  summary {
    cursor: pointer;
    padding: var(--space-1) 0;
  }
</style>
