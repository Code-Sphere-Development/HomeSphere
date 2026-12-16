<script lang="ts">
  import { bool, num, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import { PAD_KEYS, clock, mediaList, nowPlaying, stringAttr } from '$lib/media';
  import OnOffSwitch from './OnOffSwitch.svelte';
  import RemotePad from './RemotePad.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, run, commands, compact = false, part, detail = false, deviceName }: ControlProps = $props();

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
  // aria-label of a part's control: "<capability>: <part>".
  const partLabel = (key: string) => `${cap.name}: ${t(key)}`;
  const nowText = $derived([media.title, media.artist].filter(Boolean).join(' · '));
  const hasNow = $derived(nowText !== '' || !!media.image || (media.position !== undefined && !!media.duration));
  const transport = $derived(['previous', playing ? 'pause' : 'play', 'next'].filter((c) => commands.includes(c)));

  // Detail dialog.
  const nextRepeat = $derived(REPEAT[(Math.max(REPEAT.indexOf(repeat ?? 'off'), 0) + 1) % REPEAT.length]);
  const repeatMode = $derived(repeat && REPEAT.includes(repeat) ? repeat : 'off');
  const headTitle = $derived(media.title ?? (playing === undefined ? cap.name : t(playing ? 'state.playing' : 'state.paused')));
  const subLine = $derived([media.artist, media.album && media.album !== media.title ? media.album : undefined].filter(Boolean).join(' · '));
  const sourceLine = $derived([deviceName, source].filter(Boolean).join(' · '));
  const sideKey = (c: string) => ['previous', 'next'].includes(c);
</script>

{#if part}
  <!-- One row of the device page: only this part, the bare control; the row's name is the part's. -->
  {#if part === 'power'}
    <span class="part">
      {#if playing !== undefined}<span class="meta">{playing ? t('state.playing') : t('state.paused')}</span>{/if}
      <OnOffSwitch
        compact
        {on}
        disabled={disabled || !(commands.includes('turn_on') || commands.includes('turn_off'))}
        label={partLabel('controls.power')}
        onchange={(v) => run(v ? 'turn_on' : 'turn_off')}
      />
    </span>
  {:else if part === 'now'}
    <span class="part now-part" data-testid="now-playing" role="group" aria-label={partLabel('controls.part_now')}>
      {#if media.image}<img class="cover-s" src={media.image} alt={t('controls.cover')} referrerpolicy="no-referrer" loading="lazy" />{/if}
      {#if hasNow}
        <span class="now-text">
          {#if nowText}<span class="now-line" title={nowText}>{nowText}</span>{/if}
          {#if media.position !== undefined && media.duration}
            <progress max={media.duration} value={Math.min(media.position, media.duration)} aria-label={t('controls.position')}></progress>
            <span class="meta">{clock(media.position)} / {clock(media.duration)}</span>
          {/if}
        </span>
      {:else}
        <span class="value">–</span>
      {/if}
    </span>
  {:else if part === 'transport' && transport.length > 0}
    <span class="part" role="group" aria-label={partLabel('controls.part_transport')}>
      {#each transport as c (c)}
        <button
          type="button"
          class="secondary icon-only"
          {disabled}
          aria-label={`${cap.name}: ${t(`commands.${c}`)}`}
          title={t(`commands.${c}`)}
          onclick={() => run(c)}
        >
          <Icon path={appIcons[c as 'play' | 'pause' | 'next' | 'previous']} />
        </button>
      {/each}
    </span>
  {:else if part === 'shuffle' && commands.includes('shuffle')}
    <span class="part">
      <OnOffSwitch compact on={shuffle} {disabled} label={partLabel('controls.shuffle')} onchange={(v) => run('shuffle', { shuffle: v })} />
    </span>
  {:else if part === 'repeat' && commands.includes('repeat')}
    <select
      class="part-select"
      aria-label={partLabel('controls.repeat')}
      value={repeat && REPEAT.includes(repeat) ? repeat : ''}
      {disabled}
      onchange={(e) => e.currentTarget.value && run('repeat', { mode: e.currentTarget.value })}
    >
      {#if !(repeat && REPEAT.includes(repeat))}<option value="" disabled>–</option>{/if}
      {#each REPEAT as m (m)}<option value={m}>{t(`controls.repeat_${m}`)}</option>{/each}
    </select>
  {:else if part === 'mute' && commands.includes('mute')}
    <span class="part">
      <OnOffSwitch compact on={muted} {disabled} label={partLabel('controls.mute')} onchange={(v) => run('mute', { muted: v })} />
    </span>
  {:else if part === 'volume' && commands.includes('set_volume')}
    <span class="part">
      <input
        class="part-range"
        type="range"
        min="0"
        max="100"
        step="1"
        aria-label={partLabel('controls.volume')}
        value={volume ?? 0}
        {disabled}
        onchange={(e) => run('set_volume', { value: Number(e.currentTarget.value) })}
      />
      <span class="value">{volume !== undefined ? `${volume} %` : '–'}</span>
    </span>
  {:else if part === 'source' && commands.includes('select_source') && sources.length > 0}
    <select
      class="part-select"
      aria-label={partLabel('controls.source')}
      value={source ?? ''}
      {disabled}
      onchange={(e) => e.currentTarget.value && run('select_source', { source: e.currentTarget.value })}
    >
      {#if !source}<option value="" disabled>–</option>{/if}
      {#each sources as s (s)}<option value={s}>{s}</option>{/each}
    </select>
  {:else if part === 'media' && commands.includes('play_media') && items.length > 0}
    <select
      class="part-select"
      aria-label={partLabel('controls.part_media')}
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
  {:else if part === 'remote' && hasKey}
    <span class="part remote-part">
      <span class="remote" role="group" aria-label={partLabel('controls.remote')}>
        {#each padKeys as k (k)}
          <button type="button" class="secondary key" data-key={k} {disabled} onclick={() => run('send_key', { key: k })}>{keyLabel(k)}</button>
        {/each}
      </span>
      {#if otherKeys.length > 0}
        <select
          class="part-select"
          aria-label={partLabel('controls.more_keys')}
          {disabled}
          value=""
          onchange={(e) => {
            const k = e.currentTarget.value;
            e.currentTarget.value = '';
            if (k) run('send_key', { key: k });
          }}
        >
          <option value="" disabled>{t('controls.more_keys')}</option>
          {#each otherKeys as k (k)}<option value={k}>{keyLabel(k)}</option>{/each}
        </select>
      {/if}
    </span>
  {/if}
{:else}
{#if detail}
<div class="m-head">
  {#if media.image}
    <img class="m-cover" src={media.image} alt={t('controls.cover')} referrerpolicy="no-referrer" loading="lazy" />
  {:else}
    <span class="m-cover placeholder" aria-hidden="true"><Icon path={appIcons.music} size="2rem" /></span>
  {/if}
  <div class="m-text" data-testid="now-playing">
    <strong class="m-title" title={headTitle}>{headTitle}</strong>
    {#if subLine}<span class="m-sub">{subLine}</span>{/if}
    {#if sourceLine}<span class="m-sub">{sourceLine}</span>{/if}
  </div>
</div>
{#if media.position !== undefined && media.duration}
  <div class="m-progress">
    <progress max={media.duration} value={Math.min(media.position, media.duration)} aria-label={t('controls.position')}></progress>
    <span class="m-times"><span>{clock(media.position)}</span><span>{clock(media.duration)}</span></span>
  </div>
{/if}
<div class="m-keys" role="group" aria-label={t('controls.transport')}>
  {#if commands.includes('shuffle')}
    <button
      type="button"
      class="m-key toggle"
      class:active={shuffle === true}
      {disabled}
      aria-label={t('controls.shuffle')}
      aria-pressed={shuffle === true}
      onclick={() => run('shuffle', { shuffle: shuffle !== true })}><Icon path={appIcons.shuffle} size="1.4rem" /></button
    >
  {/if}
  {#each transport as c (c)}
    <button
      type="button"
      class="m-key"
      class:play={!sideKey(c)}
      {disabled}
      aria-label={t(`commands.${c}`)}
      onclick={() => run(c)}><Icon path={appIcons[c as 'play' | 'pause' | 'next' | 'previous']} size={sideKey(c) ? '1.6rem' : '2rem'} /></button
    >
  {/each}
  {#if commands.includes('repeat')}
    <button
      type="button"
      class="m-key toggle"
      class:active={repeatMode !== 'off'}
      {disabled}
      aria-label={`${t('controls.repeat')}: ${t(`controls.repeat_${repeatMode}`)}`}
      aria-pressed={repeatMode !== 'off'}
      onclick={() => run('repeat', { mode: nextRepeat })}><Icon path={repeatMode === 'one' ? appIcons.repeatOnce : appIcons.repeat} size="1.4rem" /></button
    >
  {/if}
</div>
{#if commands.includes('set_volume') || commands.includes('mute')}
  <div class="m-volume">
    {#if commands.includes('mute')}
      <button
        type="button"
        class="m-key toggle"
        class:active={muted === true}
        {disabled}
        aria-label={t('controls.mute')}
        aria-pressed={muted === true}
        onclick={() => run('mute', { muted: muted !== true })}><Icon path={muted === true ? appIcons.volumeOff : appIcons.volume} size="1.4rem" /></button
      >
    {:else}
      <span class="m-vol-icon" aria-hidden="true"><Icon path={appIcons.volume} size="1.4rem" /></span>
    {/if}
    {#if commands.includes('set_volume')}
      <input
        type="range"
        min="0"
        max="100"
        step="1"
        aria-label={t('controls.volume')}
        value={volume ?? 0}
        {disabled}
        onchange={(e) => run('set_volume', { value: Number(e.currentTarget.value) })}
      />
      <span class="m-percent">{volume !== undefined ? `${volume} %` : '–'}</span>
    {/if}
  </div>
{/if}
{:else}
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

{#if hasKey && detail}
<!-- The details dialog: a remote like a real one (RemotePad); the power switch is in the dialog's header. -->
<div class="remote-block" data-testid="detail-remote">
  <span class="lab">{t('controls.remote')}</span>
  <RemotePad keys={keys} {disabled} press={(k) => run('send_key', { key: k })} {t} />
</div>
{:else if hasKey}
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
{/if}

<style>
  .m-head {
    display: flex;
    gap: var(--space-3);
    align-items: center;
    min-width: 0;
  }
  .m-cover {
    flex: none;
    width: 5rem;
    height: 5rem;
    border-radius: var(--radius-m);
    object-fit: cover;
  }
  .m-cover.placeholder {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .m-text {
    display: grid;
    gap: 0.1rem;
    min-width: 0;
  }
  .m-title {
    font-size: var(--font-size-l, 1.1rem);
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .m-sub {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .m-progress {
    display: grid;
    gap: 0.2rem;
  }
  .m-progress progress {
    width: 100%;
    height: 0.5rem;
    appearance: none;
    border: 0;
    border-radius: 999px;
    overflow: hidden;
    background: var(--color-border-subtle);
    accent-color: var(--color-accent);
  }
  .m-progress progress::-webkit-progress-bar {
    background: var(--color-border-subtle);
  }
  .m-progress progress::-webkit-progress-value {
    background: var(--color-accent);
  }
  .m-progress progress::-moz-progress-bar {
    background: var(--color-accent);
  }
  .m-times {
    display: flex;
    justify-content: space-between;
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  .m-keys {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-3);
  }
  .m-key {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 3rem;
    height: 3rem;
    min-height: 0;
    padding: 0;
    border-radius: 50%;
    border: 1px solid transparent;
    background: none;
    color: var(--color-text);
  }
  .m-key.play {
    width: 4rem;
    height: 4rem;
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .m-key.toggle {
    color: var(--color-text-muted);
  }
  .m-key.toggle.active {
    background: var(--color-accent-soft);
    border-color: var(--color-accent);
    color: var(--color-accent);
  }
  .m-key:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .m-key:disabled {
    opacity: 0.5;
  }
  .m-volume {
    display: flex;
    align-items: center;
    gap: var(--space-3);
  }
  .m-volume input[type='range'] {
    flex: 1 1 auto;
    min-width: 0;
    min-height: 2.25rem;
    accent-color: var(--color-accent);
  }
  .m-vol-icon {
    display: inline-flex;
    width: 3rem;
    justify-content: center;
    color: var(--color-text-muted);
  }
  .m-percent {
    flex: none;
    min-width: 3rem;
    text-align: right;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  @media (max-width: 380px) {
    .m-keys {
      gap: var(--space-2);
    }
  }
  .remote-block {
    display: grid;
    gap: var(--space-2);
  }
  .lab {
    font-size: var(--font-size-s);
    letter-spacing: 0.07em;
    text-transform: uppercase;
    color: var(--color-text-muted);
    font-weight: 600;
  }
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
  /* Device page rows (a part): same widths as the other rows' dropdowns and sliders; long entries are cut, never widen the row. */
  .part {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
    max-width: 100%;
  }
  .part-select {
    width: 10rem;
    max-width: 100%;
    min-width: 0;
    text-overflow: ellipsis;
  }
  .part-range {
    width: 10rem;
    max-width: 100%;
  }
  .part .value {
    min-width: 3.25rem;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  .now-part {
    justify-content: flex-end;
    width: 100%;
  }
  .cover-s {
    width: 2.5rem;
    height: 2.5rem;
    border-radius: var(--radius-s, 0.35rem);
    object-fit: cover;
    flex: none;
  }
  .now-text {
    display: grid;
    gap: 0.1rem;
    min-width: 0;
    flex: 0 1 16rem;
  }
  .now-line {
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .now-text progress {
    width: 100%;
    accent-color: var(--color-accent);
  }
  .icon-only {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-height: 2.5rem;
    min-width: 2.5rem;
    padding: 0;
  }
  .remote-part {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    justify-items: start;
    width: 100%;
  }
  .remote-part .remote {
    width: 100%;
    max-width: 24rem;
  }
  @media (max-width: 600px) {
    .part-select {
      width: min(9rem, 45vw);
    }
    .part-range {
      width: min(7rem, 35vw);
    }
    .now-part {
      justify-content: flex-start;
    }
  }
</style>
