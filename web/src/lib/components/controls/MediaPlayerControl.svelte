<script lang="ts">
  import { bool, num, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { PAD_KEYS, clock, mediaList, nowPlaying, stringAttr } from '$lib/media';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands, compact = false }: ControlProps = $props();

  const on = $derived(bool(current.reported, 'on'));
  const playing = $derived(bool(current.reported, 'playing'));
  const volume = $derived(num(current.reported, 'volume'));
  const muted = $derived(bool(current.reported, 'muted'));
  const source = $derived(str(current.reported, 'source'));
  const shuffle = $derived(bool(current.reported, 'shuffle'));
  const repeat = $derived(str(current.reported, 'repeat'));
  const media = $derived(nowPlaying(current.reported));
  const sources = $derived.by(() => {
    const l = stringAttr(cap, 'source_list');
    if (source && !l.includes(source)) l.push(source);
    return l;
  });
  const items = $derived(mediaList(cap));
  // The keys the device declares; the pad shows the common ones among them, a list the rest.
  const keys = $derived(stringAttr(cap, 'keys'));
  const hasKey = $derived(commands.includes('send_key'));
  const padKeys = $derived(keys.length ? PAD_KEYS.filter((k) => keys.includes(k)) : [...PAD_KEYS]);
  const otherKeys = $derived(keys.filter((k) => !(PAD_KEYS as readonly string[]).includes(k)));
  const keyLabel = (k: string) => {
    const key = `controls.keys.${k}`;
    const s = t(key);
    return s === key ? k : s;
  };
  const REPEAT = ['off', 'all', 'one'];
</script>

<div class="row">
  <OnOffSwitch
    {on}
    disabled={disabled || !commands.includes('turn_on') || !commands.includes('turn_off')}
    label={cap.name}
    {compact}
    onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
  />
  <!-- Compact (main bar): the bar already says playing or paused. -->
  {#if playing !== undefined && !compact}<span class="meta">{playing ? t('state.playing') : t('state.paused')}</span>{/if}
</div>

{#if media.title || media.artist || media.album || media.image}
  <div class="now" data-testid="now-playing">
    {#if media.image}<img class="cover" src={media.image} alt={t('controls.cover')} referrerpolicy="no-referrer" loading="lazy" />{/if}
    <div class="text">
      {#if media.title}<strong class="title">{media.title}</strong>{/if}
      {#if media.artist}<span class="meta">{media.artist}</span>{/if}
      {#if media.album}<span class="meta">{media.album}</span>{/if}
      {#if media.position !== undefined && media.duration}
        <progress max={media.duration} value={Math.min(media.position, media.duration)} aria-label={t('controls.position')}></progress>
        <span class="meta">{clock(media.position)} / {clock(media.duration)}</span>
      {/if}
    </div>
  </div>
{/if}

<div class="row">
  {#each ['previous', playing ? 'pause' : 'play', 'next'].filter((c) => commands.includes(c)) as c (c)}
    <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{t(`commands.${c}`)}</button>
  {/each}
  {#if commands.includes('shuffle')}
    <button type="button" class="secondary" {disabled} aria-pressed={shuffle === true} onclick={() => run('shuffle', { shuffle: shuffle !== true })}>
      {t('controls.shuffle')}
    </button>
  {/if}
  {#if commands.includes('repeat')}
    <button
      type="button"
      class="secondary"
      {disabled}
      onclick={() => run('repeat', { mode: REPEAT[(Math.max(REPEAT.indexOf(repeat ?? 'off'), 0) + 1) % REPEAT.length] })}
    >
      {t('controls.repeat')}: {t(`controls.repeat_${repeat && REPEAT.includes(repeat) ? repeat : 'off'}`)}
    </button>
  {/if}
  {#if commands.includes('mute')}
    <button type="button" class="secondary" {disabled} aria-pressed={muted === true} onclick={() => run('mute', { muted: muted !== true })}>
      {muted === true ? t('controls.unmute') : t('controls.mute')}
    </button>
  {/if}
</div>

{#if commands.includes('set_volume')}
<label class="field">
  <span>{t('controls.volume')}{volume !== undefined ? `: ${volume} %` : ''}</span>
  <input
    type="range"
    min="0"
    max="100"
    step="1"
    value={volume ?? 0}
    {disabled}
    onchange={(e) => run('set_volume', { value: Number(e.currentTarget.value) })}
  />
</label>
{/if}

{#if commands.includes('select_source') && sources.length > 0}
<label class="field">
  <span>{t('controls.source')}</span>
  <select value={source ?? ''} {disabled} onchange={(e) => e.currentTarget.value && run('select_source', { source: e.currentTarget.value })}>
    {#if !source}<option value="" disabled>–</option>{/if}
    {#each sources as s (s)}<option value={s}>{s}</option>{/each}
  </select>
</label>
{/if}

{#if commands.includes('play_media') && items.length > 0}
<label class="field">
  <span>{t('controls.play_media')}</span>
  <select
    value=""
    {disabled}
    onchange={(e) => {
      const item = items.find((i) => i.id === e.currentTarget.value);
      e.currentTarget.value = '';
      if (item) run('play_media', item.kind ? { id: item.id, kind: item.kind } : { id: item.id });
    }}
  >
    <option value="" disabled>–</option>
    {#each items as i (i.id)}<option value={i.id}>{i.name}{i.kind ? ` (${i.kind})` : ''}</option>{/each}
  </select>
</label>
{/if}

{#if hasKey}
<div class="remote" role="group" aria-label={t('controls.remote')}>
  {#each padKeys as k (k)}
    <button type="button" class="secondary key" data-key={k} {disabled} onclick={() => run('send_key', { key: k })}>{keyLabel(k)}</button>
  {/each}
</div>
{#if otherKeys.length > 0}
<label class="field">
  <span>{t('controls.more_keys')}</span>
  <select
    {disabled}
    value=""
    onchange={(e) => {
      const k = e.currentTarget.value;
      e.currentTarget.value = '';
      if (k) run('send_key', { key: k });
    }}
  >
    <option value="" disabled>–</option>
    {#each otherKeys as k (k)}<option value={k}>{keyLabel(k)}</option>{/each}
  </select>
</label>
{/if}
{/if}

<style>
  .now {
    display: flex;
    gap: var(--space-3);
    align-items: center;
  }
  .cover {
    width: 4.5rem;
    height: 4.5rem;
    border-radius: var(--radius-m, 0.5rem);
    object-fit: cover;
    flex: none;
  }
  .text {
    display: grid;
    gap: 0.15rem;
    min-width: 0;
    flex: 1;
    max-width: 20rem;
  }
  .title {
    overflow-wrap: anywhere;
  }
  .text progress {
    width: 100%;
    accent-color: var(--color-accent);
  }
  /* Fields take the width they are given, whatever the longest option. */
  .field {
    grid-template-columns: minmax(0, 1fr);
    min-width: 0;
    max-width: 32rem;
  }
  .field select,
  .field input[type='range'] {
    width: 100%;
    min-width: 0;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .remote {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: var(--space-2);
  }
  .key {
    min-height: 2.75rem;
    padding: 0 var(--space-2);
  }
</style>
