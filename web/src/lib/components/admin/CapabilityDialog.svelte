<script lang="ts">
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import type { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { displayTypesFor, type AdminCapability, type AdminDevice, type OfflineWindow } from '$lib/admin/types';
  import Dialog from '$lib/components/Dialog.svelte';
  import { t } from '$lib/i18n';
  import { displayName } from '$lib/text';

  /**
   * The „Einstellungen“ of one capability: what the application keeps about
   * it (name, presentation, safety flags, offline expectations) and moving it
   * to another device. What the device itself offers is operated on the page.
   * Closes after a successful save, move or split.
   */
  let {
    cap,
    device,
    devices,
    confirm,
    onchanged,
    onclose
  }: {
    cap: AdminCapability;
    device: AdminDevice;
    devices: AdminDevice[];
    confirm: Confirmer;
    onchanged: () => void | Promise<void>;
    onclose: () => void;
  } = $props();

  const act = new Act();
  /* svelte-ignore state_referenced_locally */
  let f = $state({
    name: cap.name,
    display_override: cap.display_override,
    security_relevant: cap.security_relevant,
    require_pin: cap.require_pin,
    expected_offline: cap.expected_offline,
    disabled: cap.disabled ?? false,
    windows: cap.offline_windows.map((w) => ({ ...w, days: [...w.days] })) as OfflineWindow[],
    stale_minutes: cap.stale_after_seconds ? String(Math.round(cap.stale_after_seconds / 60)) : ''
  });
  let target = $state('');

  const displayChoices = $derived(displayTypesFor(cap.type));
  const others = $derived(devices.filter((d) => d.id !== device.id && !d.is_group));

  function toggleDay(w: OfflineWindow, day: number, on: boolean) {
    w.days = on ? [...w.days, day].sort() : w.days.filter((d) => d !== day);
  }

  async function done() {
    await onchanged();
    onclose();
  }

  async function save(e: Event) {
    e.preventDefault();
    const minutes = f.stale_minutes.trim() === '' ? 0 : Number(f.stale_minutes);
    if (!Number.isFinite(minutes) || minutes < 0) {
      act.error = t('admin.devices.bad_stale');
      return;
    }
    if (f.windows.some((w) => w.days.length === 0 || !w.from || !w.to)) {
      act.error = t('admin.devices.bad_window');
      return;
    }
    const ok = await act.run(() =>
      request('PATCH', `/admin/capabilities/${encodeURIComponent(cap.id)}`, {
        name: f.name,
        display_override: f.display_override,
        security_relevant: f.security_relevant,
        require_pin: f.require_pin,
        expected_offline: f.expected_offline,
        disabled: f.disabled,
        offline_windows: f.windows,
        stale_after_seconds: Math.round(minutes * 60)
      })
    );
    if (ok) await done();
  }

  async function assign() {
    if (await act.run(() => request('POST', `/admin/capabilities/${encodeURIComponent(cap.id)}/assign`, { device_id: target }))) await done();
  }
  async function split() {
    if (await act.run(() => request('POST', `/admin/capabilities/${encodeURIComponent(cap.id)}/split`))) await done();
  }
  const dayName = (d: number) => t(`admin.days.${d}`);
  // Read-only types: no command to confirm or protect with a PIN.
  const takesCommands = $derived(!['sensor', 'binary_sensor', 'event'].includes(cap.type));
</script>

<Dialog title={t('admin.devices.cap_settings_title', { name: cap.name })} oncancel={onclose} closable>
  <p class="meta ident">{cap.type} · {cap.key}</p>
  <form onsubmit={save}>
    <label class="field"><span>{t('common.display_name')}</span><input bind:value={f.name} required /></label>
    <label class="field">
      <span>{t('admin.devices.display_as')}</span>
      <select bind:value={f.display_override}>
        <option value="">{t('admin.devices.display_auto', { type: label('display_types', cap.display_type) })}</option>
        {#each displayChoices as d (d)}<option value={d}>{label('display_types', d)}</option>{/each}
      </select>
    </label>
    <!-- Both only guard commands (confirmation, PIN); sensors, binary sensors and events take none. -->
    {#if takesCommands}
      <label class="field inline"><input type="checkbox" bind:checked={f.security_relevant} /> {t('admin.devices.security_relevant')}</label>
      <label class="field inline"><input type="checkbox" bind:checked={f.require_pin} /> {t('admin.devices.require_pin')}</label>
    {/if}
    <label class="field inline"><input type="checkbox" bind:checked={f.expected_offline} /> {t('admin.devices.expected_offline')}</label>
    <label class="field inline"><input type="checkbox" bind:checked={f.disabled} /> {t('admin.devices.disabled')}</label>
    {#if f.disabled}<p class="meta">{t('admin.devices.disabled_hint')}</p>{/if}

    <fieldset class="choices windows">
      <legend>{t('admin.devices.offline_windows')}</legend>
      {#each f.windows as w, i (i)}
        <div class="window">
          <div class="row">
            {#each [1, 2, 3, 4, 5, 6, 7] as d (d)}
              <label><input type="checkbox" checked={w.days.includes(d)} onchange={(e) => toggleDay(w, d, e.currentTarget.checked)} /> {dayName(d)}</label>
            {/each}
          </div>
          <div class="row">
            <label class="field"><span>{t('admin.devices.window_from')}</span><input type="time" bind:value={w.from} required /></label>
            <label class="field"><span>{t('admin.devices.window_to')}</span><input type="time" bind:value={w.to} required /></label>
            <button type="button" class="secondary" onclick={() => (f.windows = f.windows.filter((_, j) => j !== i))}>{t('admin.devices.window_remove')}</button>
          </div>
        </div>
      {/each}
      <button type="button" class="secondary" onclick={() => (f.windows = [...f.windows, { days: [], from: '00:00', to: '06:00' }])}>{t('admin.devices.window_add')}</button>
    </fieldset>

    <label class="field">
      <span>{t('admin.devices.stale_after')}</span>
      <input type="number" min="0" step="1" bind:value={f.stale_minutes} />
      <span class="meta">{t('admin.devices.stale_hint')}</span>
    </label>

    {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={onclose}>{t('common.cancel')}</button>
      <button type="submit" disabled={act.busy}>{t('common.save')}</button>
    </div>
  </form>

  <div class="row move">
    <label class="field">
      <span>{t('admin.devices.move_to')}</span>
      <select bind:value={target}>
        <option value="" disabled></option>
        {#each others as d (d.id)}<option value={d.id}>{displayName(d.name)}</option>{/each}
      </select>
    </label>
    <button
      type="button"
      class="secondary"
      disabled={!target || act.busy}
      onclick={() => confirm.ask(t('admin.devices.confirm_move', { cap: cap.name, device: devices.find((d) => d.id === target)?.name ?? '' }), assign, t('admin.devices.move'))}
    >
      {t('admin.devices.move')}
    </button>
    {#if device.capabilities.length > 1}
      <button type="button" class="secondary" disabled={act.busy} onclick={() => confirm.ask(t('admin.devices.confirm_split', { cap: cap.name }), split, t('admin.devices.split'))}>
        {t('admin.devices.split')}
      </button>
    {/if}
  </div>
</Dialog>

<style>
  .ident {
    margin: 0 0 0.6rem;
  }
  .window {
    display: grid;
    gap: 0.4rem;
    width: 100%;
    margin-bottom: 0.5rem;
  }
  .move {
    margin-top: 1rem;
    padding-top: 0.8rem;
    border-top: 1px solid var(--color-border-subtle);
    align-items: end;
  }
</style>
