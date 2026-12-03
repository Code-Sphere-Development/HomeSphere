<script lang="ts">
  import { mdiChevronDown, mdiChevronLeft, mdiChevronRight, mdiChevronUp } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { str } from '$lib/devices';
  import { PAD_KEYS, mediaList, stringAttr } from '$lib/media';
  import type { WidgetProps } from '../contract';
  import { isReadOnly, tileName, unavailableReason } from './describe';

  /**
   * `media_remote`: the remote control of a media player or TV (Apple TV):
   * a d-pad (up/down/left/right/select), back/home/menu/play-pause and
   * volume keys, all sent as `send_key`; only the keys the device declares in
   * attributes.keys (none declared: the common ones). The app picker comes
   * from attributes.media_list (`play_media`).
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const unavailable = $derived(s?.availability === 'unavailable');
  const locked = $derived(!b || !s || unavailable || isReadOnly(readOnly, b.cap));
  const offered = $derived(new Set([...(b?.cap.commands ?? []), ...(b ? stringAttr(b.cap, 'supported_commands') : [])]));
  const keys = $derived.by(() => {
    const declared = b ? stringAttr(b.cap, 'keys') : [];
    return new Set<string>(declared.length ? declared : PAD_KEYS);
  });
  const canKey = $derived(offered.has('send_key'));
  const apps = $derived(offered.has('play_media') && b ? mediaList(b.cap) : []);
  const app = $derived(s ? str(s.reported, 'source') : undefined);

  const label = (k: string) => {
    const key = `controls.keys.${k}`;
    const text = host.t(key);
    return text === key ? k : text;
  };
  const run = (name: string, args?: Record<string, unknown>) => b && void host.command(b.cap.id, name, args).catch(() => {});
  const press = (k: string) => run('send_key', { key: k });

  const arrows: Record<string, string> = { up: mdiChevronUp, down: mdiChevronDown, left: mdiChevronLeft, right: mdiChevronRight };
  // The d-pad grid: [key, row, column].
  const pad: [string, number, number][] = [['up', 1, 2], ['left', 2, 1], ['select', 2, 2], ['right', 2, 3], ['down', 3, 2]];
  const row2 = ['back', 'home', 'menu', 'play_pause'];
  const volume = ['volume_down', 'volume_up'];
  const known = [...pad.map((p) => p[0]), ...row2, ...volume];
  // Keys the device declares beyond the pad (sorted by name, in the order of the declaration otherwise).
  const rest = $derived([...keys].filter((k) => !known.includes(k)).sort((a, c) => a.localeCompare(c)));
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
      <div class="pad" role="group" aria-label={host.t('controls.remote')}>
        {#each pad.filter(([k]) => keys.has(k)) as [k, r, c] (k)}
          <button
            type="button"
            class={k === 'select' ? '' : 'secondary'}
            style:grid-row={r}
            style:grid-column={c}
            data-key={k}
            disabled={locked}
            aria-label={label(k)}
            onclick={() => press(k)}
          >
            {#if arrows[k]}<Icon path={arrows[k]} size="1.6rem" />{:else}{label(k)}{/if}
          </button>
        {/each}
      </div>
      <div class="row">
        {#each [...row2, ...volume, ...rest].filter((k) => keys.has(k)) as k (k)}
          <button type="button" class="secondary" data-key={k} disabled={locked} onclick={() => press(k)}>{label(k)}</button>
        {/each}
      </div>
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
    align-content: start;
    gap: var(--space-3);
  }
  header {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .pad {
    display: grid;
    grid-template-columns: repeat(3, 3.5rem);
    grid-template-rows: repeat(3, 3.5rem);
    gap: var(--space-2);
    justify-content: center;
  }
  .pad button {
    min-height: 0;
    padding: 0;
    display: inline-grid;
    place-items: center;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    justify-content: center;
  }
  .row button {
    min-height: 2.75rem;
    padding: 0 var(--space-3);
  }
  .field {
    display: grid;
    gap: 0.15rem;
  }
</style>
