<script lang="ts">
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import type { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { displayTypesFor, type AdminCapability, type AdminDevice, type OfflineWindow } from '$lib/admin/types';
  import { t } from '$lib/i18n';

  /** One capability of a device: presentation, safety flags, offline expectations, moving. */
  let {
    cap,
    device,
    devices,
    confirm,
    onchanged
  }: { cap: AdminCapability; device: AdminDevice; devices: AdminDevice[]; confirm: Confirmer; onchanged: () => void | Promise<void> } = $props();

  const uid = `cap-${Math.random().toString(36).slice(2)}`;
  const act = new Act();
  /* svelte-ignore state_referenced_locally */
  let f = $state({
    name: cap.name,
    display_override: cap.display_override,
    security_relevant: cap.security_relevant,
    require_pin: cap.require_pin,
    expected_offline: cap.expected_offline,
    windows: cap.offline_windows.map((w) => ({ ...w, days: [...w.days] })) as OfflineWindow[],
    stale_minutes: cap.stale_after_seconds ? String(Math.round(cap.stale_after_seconds / 60)) : ''
  });
  let target = $state('');
  let saved = $state(false);

  const displayChoices = $derived(displayTypesFor(cap.type));
  const others = $derived(devices.filter((d) => d.id !== device.id && !d.is_group));

  function toggleDay(w: OfflineWindow, day: number, on: boolean) {
    w.days = on ? [...w.days, day].sort() : w.days.filter((d) => d !== day);
  }

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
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
        offline_windows: f.windows,
        stale_after_seconds: Math.round(minutes * 60)
      })
    );
    if (ok) {
      saved = true;
      await onchanged();
    }
  }

  async function assign() {
    if (await act.run(() => request('POST', `/admin/capabilities/${encodeURIComponent(cap.id)}/assign`, { device_id: target }))) await onchanged();
  }
  async function split() {
    if (await act.run(() => request('POST', `/admin/capabilities/${encodeURIComponent(cap.id)}/split`))) await onchanged();
  }
  const dayName = (d: number) => t(`admin.days.${d}`);
</script>

<section class="card" aria-labelledby={`${uid}-h`}>
  <h3 id={`${uid}-h`}>{cap.name} <span class="meta">({cap.type}, {cap.key})</span></h3>
  <form onsubmit={save}>
    <label class="field"><span>{t('common.display_name')}</span><input bind:value={f.name} required /></label>
    <label class="field">
      <span>{t('admin.devices.display_as')}</span>
      <select bind:value={f.display_override}>
        <option value="">{t('admin.devices.display_auto', { type: label('display_types', cap.display_type) })}</option>
        {#each displayChoices as d (d)}<option value={d}>{label('display_types', d)}</option>{/each}
      </select>
    </label>
    <label class="field inline"><input type="checkbox" bind:checked={f.security_relevant} /> {t('admin.devices.security_relevant')}</label>
    <label class="field inline"><input type="checkbox" bind:checked={f.require_pin} /> {t('admin.devices.require_pin')}</label>
    <label class="field inline"><input type="checkbox" bind:checked={f.expected_offline} /> {t('admin.devices.expected_offline')}</label>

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
    {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
    <div class="actions"><button type="submit" disabled={act.busy}>{t('common.save')}</button></div>
  </form>

  <div class="row move">
    <label class="field">
      <span>{t('admin.devices.move_to')}</span>
      <select bind:value={target}>
        <option value="" disabled></option>
        {#each others as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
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
</section>

<style>
  h3 {
    margin: 0 0 0.6rem;
    font-size: 1rem;
  }
  .window {
    display: grid;
    gap: 0.4rem;
    width: 100%;
    margin-bottom: 0.5rem;
  }
  .move {
    margin-top: 0.8rem;
    align-items: end;
  }
</style>
