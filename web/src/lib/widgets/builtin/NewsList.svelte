<script lang="ts">
  import { mdiAlertOutline } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { shows } from '../display';
  import { fitRows } from '../fit-rows';
  import { newsItems, newsStale } from '../news';
  import type { WidgetProps } from '../contract';
  import { tileName } from './describe';

  /**
   * `news_list` (Nachrichten): a list of headlines from a sensor capability
   * (the bound one): an array of objects under `key` (default "schlagzeilen")
   * of its state or attributes. `field_title|link|source|age|category|important`
   * name the keys of one object (defaults titel, link, quelle, alter,
   * kategorie, wichtig); `max_items` (default 5), `truncate` (characters per
   * title, 0 = whole), `categories` ([{name, emoji}]) put an emoji before the
   * title. A truthy `stale_key` (default "veraltet") shows a warning that the
   * list may be out of date. Titles are text only; a link is rendered only
   * when it is https, as a new-tab link with rel noopener noreferrer.
   * Display: `show_source`, `show_age`.
   */
  let { bound, config, host, size }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const items = $derived(s && b ? newsItems(s.reported, b.cap.attributes, config) : []);
  const stale = $derived(s && b ? newsStale(s.reported, b.cap.attributes, config) : false);
  const unavailable = $derived(s?.availability === 'unavailable');
  const showSource = $derived(shows(config, 'show_source'));
  const showAge = $derived(shows(config, 'show_age'));
  const title = $derived(b ? tileName(b, config) : '');
</script>

{#if b && s}
  <div class="news" use:fitRows={(n) => host.t('widgets.more_rows', { n })}>
    <h3>{title}</h3>
    {#if unavailable}
      <p class="meta" role="status">{host.t('tile.unavailable')}</p>
    {:else}
      {#if stale}
        <p class="stale" role="status"><Icon path={mdiAlertOutline} size="1.1em" />{host.t('widgets.news.stale')}</p>
      {/if}
      {#if items.length === 0}
        <p class="meta">{host.t('widgets.news.empty')}</p>
      {:else}
        <ul class:compact={size.h < 2}>
          {#each items as it, i (i)}
            <li class:important={it.important}>
              {#if it.emoji}<span class="emoji" aria-hidden="true">{it.emoji}</span>{/if}
              <span class="body">
                <span class="headline">
                  {#if it.link}<a href={it.link} target="_blank" rel="noopener noreferrer">{it.title}</a>{:else}{it.title}{/if}
                  {#if it.important}<span class="imp">{host.t('widgets.news.important')}</span>{/if}
                </span>
                {#if (showSource && it.source) || (showAge && it.age) || it.category}
                  <span class="meta sub">{[showSource ? it.source : '', showAge ? it.age : ''].filter(Boolean).join(' · ')}{#if it.category && !it.emoji}{showSource && it.source || showAge && it.age ? ' · ' : ''}{it.category}{/if}</span>
                {/if}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .news {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  h3 {
    margin: 0 0 var(--space-2);
    font-size: var(--font-size-m);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  p {
    margin: 0;
  }
  .stale {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    margin-bottom: var(--space-2);
    color: var(--color-warn);
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  li {
    display: flex;
    gap: var(--space-2);
    align-items: flex-start;
    min-width: 0;
    font-size: var(--font-size-s);
    line-height: 1.3;
  }
  .emoji {
    flex: none;
  }
  .body {
    min-width: 0;
    display: grid;
    gap: 1px;
  }
  .headline {
    overflow-wrap: anywhere;
  }
  .headline a {
    color: inherit;
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .headline a:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .important .headline {
    font-weight: 700;
  }
  .imp {
    margin-left: var(--space-1);
    padding: 0 var(--space-1);
    border-radius: var(--radius-s);
    background: var(--color-warn);
    color: #fff;
    font-size: var(--font-size-xs, 0.7rem);
    font-weight: 600;
    white-space: nowrap;
  }
  .sub {
    font-size: var(--font-size-xs, 0.7rem);
  }
  /* Narrow: headlines only. */
  @container tile (max-width: 12rem) {
    .sub {
      display: none;
    }
  }
  /* One row high: the first headline, one line. */
  @container tile (max-height: 6.5rem) {
    h3,
    .sub {
      display: none;
    }
    li:nth-child(n + 2) {
      display: none;
    }
    .headline {
      display: -webkit-box;
      -webkit-box-orient: vertical;
      -webkit-line-clamp: 2;
      line-clamp: 2;
      overflow: hidden;
    }
    .news {
      display: flex;
      align-items: center;
      overflow: hidden;
    }
  }
</style>
