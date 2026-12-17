<script lang="ts">
  import RemotePad from '$lib/components/controls/RemotePad.svelte';
  import { str } from '$lib/devices';
  import { mediaList, stringAttr } from '$lib/media';
  import type { WidgetProps } from '../contract';
  import { isReadOnly, tileName, unavailableReason } from './describe';

  /**
   * `media_remote`: the remote control of a media player or TV (Apple TV):
   * the shared RemotePad (d-pad, back/home/menu, volume, play/pause, channel;
   * all sent as `send_key`); only the keys the device declares in
   * attributes.keys (none declared: the common ones). The app picker comes
   * from attributes.media_list (`play_media`).
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const unavailable = $derived(s?.availability === 'unavailable');
  const locked = $derived(!b || !s || unavailable || isReadOnly(readOnly, b.cap));
  const offered = $derived(new Set([...(b?.cap.commands ?? []), ...(b ? stringAttr(b.cap, 'supported_commands') : [])]));
  const declared = $derived(b ? stringAttr(b.cap, 'keys') : []);
  const canKey = $derived(offered.has('send_key'));
  const apps = $derived(offered.has('play_media') && b ? mediaList(b.cap) : []);
  const app = $derived(s ? str(s.reported, 'source') : undefined);

  const run = (name: string, args?: Record<string, unknown>) => b && void host.command(b.cap.id, name, args).catch(() => {});
  const press = (k: string) => run('send_key', { key: k });

</script>

{#if b && s}
  <div class="remote" data-testid="media-remote">
    <header>
      <strong>{tileName(b, config)}</strong>
      {#if unavailable}
        <span class="meta" role="status">{host.t('tile.unavailable')}{#if unavailableReason(s, host.t)}: {unavailableReason(s, host.t)}{/if}</span>
      {/if}
    </header>

    {#if canKey}
      <RemotePad keys={declared} disabled={locked} press={press} t={host.t} />
    {:else}
      <p class="meta" role="status">{host.t('widgets.remote.no_keys')}</p>
    {/if}

    {#if apps.length > 0}
      <label class="field">
        <span class="meta">{host.t('widgets.remote.apps')}</span>
        <select
          value=""
          disabled={locked}
          onchange={(e) => {
            const item = apps.find((i) => i.id === e.currentTarget.value);
            e.currentTarget.value = '';
            if (item) run('play_media', item.kind ? { id: item.id, kind: item.kind } : { id: item.id });
          }}
        >
          <option value="" disabled>{app ? (apps.find((i) => i.id === app)?.name ?? app) : '–'}</option>
          {#each apps as i (i.id)}<option value={i.id}>{i.name}</option>{/each}
        </select>
      </label>
    {/if}
  </div>
{/if}

<style>
  .remote {
    height: 100%;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    grid-template-columns: minmax(0, 1fr); /* shrinkable: a long option must not widen the card */
    align-content: start;
    gap: var(--space-3);
  }
  header {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .field {
    display: grid;
    gap: 0.15rem;
    min-width: 0;
  }
  .field select {
    max-width: 100%;
    min-width: 0;
    text-overflow: ellipsis;
  }
</style>
