<script lang="ts">
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';
  import { kioskPatch } from '$lib/kiosk';
  import { reloadMe, type Client } from '$lib/stores/app';
  import { refresh } from '$lib/stores/session';
  import { THEMES } from '$lib/theme/theme';

  /** "Meine Endgeräte": name, fixed form factor, colour scheme, sign out, copy settings. */
  let clients = $state<Client[] | null>(null);
  let names = $state<Record<string, string>>({});
  let copyTarget = $state<Record<string, string>>({});
  let error = $state('');
  let notice = $state('');
  let busy = $state(false);

  // This client first, then the most recently used; signed-out ones last.
  function sorted(list: Client[]): Client[] {
    return [...list].sort(
      (a, b) =>
        Number(b.current) - Number(a.current) ||
        Number(a.revoked) - Number(b.revoked) ||
        b.last_seen_at.localeCompare(a.last_seen_at) ||
        a.id.localeCompare(b.id)
    );
  }

  async function load() {
    error = '';
    try {
      const r = await request<{ clients: Client[] }>('GET', '/me/clients');
      clients = sorted(r.clients);
      names = Object.fromEntries(clients.map((c) => [c.id, c.name]));
    } catch (e) {
      error = errorMessage(e);
    }
  }

  $effect(() => {
    void load();
  });

  async function act(fn: () => Promise<unknown>, done: string) {
    busy = true;
    error = '';
    notice = '';
    try {
      await fn();
      notice = done;
      await load();
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }

  const patch = (c: Client, body: Record<string, unknown>) =>
    act(async () => {
      await request('PATCH', `/me/clients/${encodeURIComponent(c.id)}`, body);
      if (c.current) await reloadMe(); // the shell follows form factor and colour scheme at once
    }, t('common.saved'));

  const revoke = (c: Client) =>
    act(async () => {
      await request('DELETE', `/me/clients/${encodeURIComponent(c.id)}`);
      if (c.current) await refresh(); // signed out here: back to the login
    }, t('settings.client_revoked'));

  const copy = (c: Client) => {
    const target = copyTarget[c.id];
    if (!target) return;
    return act(
      () => request('POST', `/me/clients/${encodeURIComponent(c.id)}/copy-settings-to/${encodeURIComponent(target)}`),
      t('settings.client_copied')
    );
  };

  const others = (c: Client) => (clients ?? []).filter((o) => o.id !== c.id && !o.revoked);
  const label = (c: Client) => c.name || t('settings.client_unnamed');
</script>

{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if notice}<p class="meta" role="status">{notice}</p>{/if}
{#if clients === null && !error}
  <p class="meta">{t('common.loading')}</p>
{:else if clients}
  <ul class="clients">
    {#each clients as c (c.id)}
      <li class="client" class:revoked={c.revoked}>
        <!-- A compact list: this client unfolded, the others open on demand. -->
        <details open={c.current}>
          <summary>
            <span class="head">
              <strong>{label(c)}</strong>
              {#if c.current}<span class="tag">{t('settings.client_current')}</span>{/if}
              {#if c.revoked}<span class="tag">{t('settings.client_signed_out')}</span>{/if}
            </span>
            <span class="meta">{t('settings.client_last_seen', { time: formatDate(new Date(c.last_seen_at)) })}</span>
          </summary>
          <div class="body">
            <p class="meta ua">{c.user_agent}</p>
            {#if !c.revoked}
              <form class="inline" onsubmit={(e) => (e.preventDefault(), patch(c, { name: names[c.id]?.trim() ?? '' }))}>
                <label class="field">
                  <span>{t('settings.client_name')}</span>
                  <input bind:value={names[c.id]} maxlength="100" />
                </label>
                <button type="submit" class="secondary" disabled={busy}>{t('common.save')}</button>
              </form>
              <label class="field">
                <span>{t('settings.client_form_factor')}</span>
                <select
                  value={c.form_factor_override ?? 'auto'}
                  disabled={busy}
                  onchange={(e) => {
                    const v = e.currentTarget.value;
                    void patch(c, { form_factor_override: v === 'auto' ? null : v });
                  }}
                >
                  <option value="auto">{t('settings.ff_auto')}</option>
                  <option value="phone">{t('settings.ff_phone')}</option>
                  <option value="tablet">{t('settings.ff_tablet')}</option>
                  <option value="desktop">{t('settings.ff_desktop')}</option>
                </select>
              </label>
              <label class="field">
                <span>{t('settings.theme')}</span>
                <select
                  value={c.theme ?? 'inherit'}
                  disabled={busy}
                  onchange={(e) => {
                    const v = e.currentTarget.value;
                    void patch(c, { theme: v === 'inherit' ? null : v });
                  }}
                >
                  <option value="inherit">{t('settings.theme_inherit')}</option>
                  {#each THEMES as th (th)}<option value={th}>{t(`settings.theme_${th}`)}</option>{/each}
                </select>
              </label>
              <fieldset class="kiosk">
                <legend>{t('settings.kiosk')}</legend>
                <p class="meta">{t('settings.kiosk_hint')}</p>
                <label class="field inline">
                  <input
                    type="checkbox"
                    checked={c.kiosk}
                    disabled={busy}
                    onchange={(e) => void patch(c, kioskPatch({ kiosk: e.currentTarget.checked }))}
                  />
                  <span>{t('settings.kiosk')}</span>
                </label>
                <label class="field">
                  <span>{t('settings.kiosk_idle')}</span>
                  <input
                    type="number"
                    min="1"
                    max="120"
                    value={c.kiosk_idle_minutes}
                    disabled={busy}
                    onchange={(e) => {
                      const n = Math.round(e.currentTarget.valueAsNumber);
                      if (n >= 1 && n <= 120) void patch(c, kioskPatch({ idle: n }));
                      else e.currentTarget.value = String(c.kiosk_idle_minutes);
                    }}
                  />
                </label>
                <div class="inline">
                  <label class="field inline">
                    <input
                      type="checkbox"
                      checked={c.kiosk_dim !== null}
                      disabled={busy}
                      onchange={(e) => void patch(c, kioskPatch({ dim: e.currentTarget.checked ? { from: '22:00', to: '06:00' } : null }))}
                    />
                    <span>{t('settings.kiosk_dim')}</span>
                  </label>
                  {#if c.kiosk_dim}
                    <label class="field">
                      <span>{t('settings.kiosk_dim_from')}</span>
                      <input
                        type="time"
                        value={c.kiosk_dim.from}
                        disabled={busy}
                        onchange={(e) => e.currentTarget.value && void patch(c, kioskPatch({ dim: { from: e.currentTarget.value, to: c.kiosk_dim!.to } }))}
                      />
                    </label>
                    <label class="field">
                      <span>{t('settings.kiosk_dim_to')}</span>
                      <input
                        type="time"
                        value={c.kiosk_dim.to}
                        disabled={busy}
                        onchange={(e) => e.currentTarget.value && void patch(c, kioskPatch({ dim: { from: c.kiosk_dim!.from, to: e.currentTarget.value } }))}
                      />
                    </label>
                  {/if}
                </div>
              </fieldset>
              {#if others(c).length > 0}
                <div class="inline copy">
                  <label class="field">
                    <span>{t('settings.client_copy_to')}</span>
                    <select bind:value={copyTarget[c.id]}>
                      <option value="">–</option>
                      {#each others(c) as o (o.id)}<option value={o.id}>{label(o)}</option>{/each}
                    </select>
                  </label>
                  <button type="button" class="secondary" disabled={busy || !copyTarget[c.id]} onclick={() => copy(c)}>
                    {t('settings.client_copy')}
                  </button>
                </div>
              {/if}
              <div class="actions">
                <button type="button" class="danger" disabled={busy} onclick={() => revoke(c)}>
                  {c.current ? t('settings.client_revoke_current') : t('settings.client_revoke')}
                </button>
              </div>
            {/if}
          </div>
        </details>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .clients {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
  }
  .client + .client {
    border-top: 1px solid var(--color-border-subtle);
  }
  .client.revoked {
    opacity: 0.7;
  }
  summary {
    list-style: none;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-3);
    min-height: 2.75rem;
    padding: var(--space-2) var(--space-1);
    cursor: pointer;
    border-radius: var(--radius-m);
  }
  summary::-webkit-details-marker {
    display: none;
  }
  summary::after {
    content: '';
    flex: none;
    width: 0.4rem;
    height: 0.4rem;
    margin-inline: var(--space-1);
    border-right: 2px solid var(--color-text-muted);
    border-bottom: 2px solid var(--color-text-muted);
    transform: rotate(-45deg);
    transition: transform 0.15s;
  }
  details[open] > summary::after {
    transform: translateY(-2px) rotate(45deg);
  }
  summary:hover {
    background: color-mix(in srgb, var(--color-text) 4%, transparent);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  summary .meta {
    margin-inline-start: auto;
  }
  /* Details in columns on wide screens; long texts and the kiosk part span the row. */
  .body {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(17rem, 100%), 1fr));
    align-items: end;
    gap: var(--space-3);
    padding: var(--space-1) var(--space-1) var(--space-4);
  }
  .body > .ua,
  .body > .kiosk,
  .body > .actions,
  .body > .copy {
    grid-column: 1 / -1;
  }
  .ua {
    margin: 0;
    word-break: break-word;
  }
  .tag {
    font-size: var(--font-size-xs);
    padding: 0.05rem 0.5rem;
    border-radius: 1rem;
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .inline {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-2);
  }
  .kiosk {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(15rem, 100%), 1fr));
    align-items: end;
    gap: var(--space-2) var(--space-3);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m);
    padding: var(--space-2) var(--space-3) var(--space-3);
    margin: 0;
  }
  .kiosk .meta,
  .kiosk .inline {
    margin: 0;
    grid-column: 1 / -1;
  }
  .inline .field {
    flex: 1 1 12rem;
  }
</style>
