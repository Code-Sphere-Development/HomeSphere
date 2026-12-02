<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { goto } from '$app/navigation';
  import { request } from '$lib/api';
  import { locale } from '$lib/i18n';
  import { createBridge as createPluginBridge } from '$lib/plugins';
  import { createBridge, type Bridge, type BridgeHandlers } from '$lib/sandbox/bridge';
  import Dialog from './Dialog.svelte';
  import { t } from '$lib/i18n';
  import { createExternalOpener, openInNewTab, platformUserActive } from '$lib/sandbox/external';
  import { INIT_TYPE, MAX_PAGE_HEIGHT, navigateTarget, sanitizeCatalog, type Catalog } from '$lib/sandbox/protocol';
  import { refreshDelay, type TokenLifetime } from '$lib/sandbox/refresh';
  import { currentTheme } from '$lib/sandbox/theme';
  import type { HistoryRange, WidgetHost, WidgetProps } from '$lib/widgets/contract';

  /**
   * Foreign UI code (a market plugin's page, a sandboxed widget) in the
   * sandbox frame (spec 10.2/10.3): <iframe sandbox="allow-scripts"> with an
   * opaque origin, its document under a token path the core issues for
   * exactly this origin (and, for widgets, these capabilities). After the
   * frame's load it gets one end of a MessageChannel; the bridge on the
   * other end answers only the documented interface, through the widget's
   * own host or the plugin's own actions.
   *
   * The frame is created anew (with a new token) before its token expires
   * and when it floods the bridge.
   */
  let {
    kind,
    origin,
    script,
    element,
    page = '',
    messages,
    widgetType = '',
    capabilityIds = [],
    widgetProps,
    host,
    onError
  }: {
    kind: 'page' | 'widget';
    /** "plugin:<id>" or "package:<id>". */
    origin: string;
    /** The module, relative to the origin's assets. */
    script: string;
    element: string;
    /** Pages: the page ID. */
    page?: string;
    /** Pages: the plugin's translations (language → key → text), given to the frame with its init. */
    messages?: Catalog;
    /** Widgets: the widget type. */
    widgetType?: string;
    /** Widgets: the bound capabilities (their snapshots open under the token). */
    capabilityIds?: string[];
    widgetProps?: Omit<WidgetProps, 'host'>;
    host?: WidgetHost;
    onError: (message: string) => void;
  } = $props();

  /** The frame must report ready by then (the runtime itself waits 10 s for the element). */
  const READY_TIMEOUT_MS = 20_000;
  /**
   * Reloads after an overload before the frame counts as failed: every
   * reload costs a token, and the core keeps a bounded number per session
   * (a flooding frame must not push out the tokens of the other frames).
   */
  const MAX_OVERLOAD_RELOADS = 3;

  interface TokenResponse extends TokenLifetime {
    token: string;
    base_url: string;
  }

  let container = $state<HTMLDivElement>();
  let pageHeight = $state<number | null>(null);
  /** The open question "Externe Seite öffnen: host?" (one at a time). */
  let externalAsk = $state<{ host: string; url: string; answer: (ok: boolean) => void } | null>(null);
  const askExternal = (host: string, url: string) =>
    new Promise<boolean>((resolve) => {
      externalAsk = {
        host,
        url,
        answer: (ok) => {
          externalAsk = null;
          resolve(ok);
        }
      };
    });
  const openExternal = createExternalOpener({ confirm: askExternal, open: openInNewTab, userActive: platformUserActive });

  /** Plain data (no state proxies) that survives structured cloning. */
  const plain = (v: unknown): unknown => (v === undefined ? null : JSON.parse(JSON.stringify(v)));

  // Content keys: the frame is rebuilt only when what the token stands for
  // changes, the props pushed only when their content changes.
  const capKey = $derived(JSON.stringify([...new Set(capabilityIds)].sort()));
  const propsJSON = $derived(widgetProps ? JSON.stringify(widgetProps) : '');

  /** What the running frame offers the component. */
  interface Session {
    stop(): void;
    pushProps(): void;
    pushTheme(): void;
    hostChanged(): void;
  }
  let session: Session | null = null;

  function startSession(target: HTMLDivElement, caps: string[]): Session {
    const [originKind, originId] = origin.split(':', 2);
    const pluginId = originKind === 'plugin' ? originId : '';
    let stopped = false;
    let bridge: Bridge | null = null;
    let frame: HTMLIFrameElement | null = null;
    let refreshTimer: ReturnType<typeof setTimeout> | undefined;
    let readyTimer: ReturnType<typeof setTimeout> | undefined;
    let unsubscribe: (() => void) | null = null;
    let failed = false;
    let overloadReloads = 0;

    const currentHost = (): WidgetHost => {
      if (!host) throw new Error('not_allowed');
      return host;
    };

    const teardown = () => {
      clearTimeout(refreshTimer);
      clearTimeout(readyTimer);
      unsubscribe?.();
      unsubscribe = null;
      bridge?.close();
      bridge = null;
      frame?.remove();
      frame = null;
    };

    const fail = (message: string) => {
      if (stopped || failed) return;
      failed = true;
      teardown();
      onError(message);
    };

    const pushTheme = () => bridge?.push('theme', { ...currentTheme(), lang: $locale });
    const pushProps = () => {
      if (kind === 'widget' && propsJSON) bridge?.push('props', JSON.parse(propsJSON));
    };
    // The states of the bound capabilities: all of them now, then every change.
    const hostChanged = () => {
      unsubscribe?.();
      unsubscribe = null;
      if (kind !== 'widget' || !bridge || !host) return;
      const h = host;
      const ids = (widgetProps?.bound ?? []).map((b) => b.cap.id);
      try {
        for (const capId of ids) {
          const state = h.state(capId);
          if (state) bridge.push('state', { capId, state: plain(state) });
        }
        if (ids.length) unsubscribe = h.subscribe(ids, (capId, state) => bridge?.push('state', { capId, state: plain(state) }));
      } catch (e) {
        console.warn('sandbox: states not forwarded:', e instanceof Error ? e.message : e);
      }
    };

    const widgetHandlers: BridgeHandlers = {
      state: ({ capId }) => plain(currentHost().state(capId as string)),
      // Every state of a bound capability is pushed anyway: (un)subscribing
      // only checks that the capabilities are bound.
      subscribe: ({ capIds }) => {
        for (const id of capIds as string[]) currentHost().state(id);
        return null;
      },
      unsubscribe: () => null,
      command: ({ capId, name, args }) =>
        currentHost().command(capId as string, name as string, (args ?? {}) as Record<string, unknown>),
      history: async ({ capId, range }) => plain(await currentHost().history(capId as string, range as HistoryRange)),
      snapshotUrl: ({ capId }) => {
        currentHost().snapshotUrl(capId as string);
        return `snapshot/${encodeURIComponent(capId as string)}`;
      },
      openDetails: ({ capId }) => currentHost().openDetails(capId as string)
    };
    const pluginBridge = createPluginBridge();
    const pageHandlers: BridgeHandlers = {
      pluginAction: async ({ plugin, action, payload }) => {
        // Only the frame's own plugin: the ID comes from the token's origin.
        if (plugin !== undefined && plugin !== pluginId) throw new Error('not_allowed');
        return plain(await pluginBridge.pluginAction(pluginId, action as string, payload));
      },
      navigate: async ({ path }) => {
        const to = navigateTarget(path, pluginId, location.origin);
        if (to === null) throw new Error('not_allowed');
        await goto(to);
        return null;
      },
      openExternal: ({ url, gesture }) => openExternal({ url, gesture }),
      resize: ({ height }) => {
        pageHeight = Math.min(Math.ceil(height as number), MAX_PAGE_HEIGHT);
        return null;
      }
    };
    const handlers: BridgeHandlers = {
      ...(kind === 'widget' ? widgetHandlers : pageHandlers),
      ready: () => {
        clearTimeout(readyTimer);
        return null;
      },
      error: ({ message }) => {
        fail(typeof message === 'string' && message ? message : 'frame error');
        return null;
      }
    };

    function onOverload() {
      if (++overloadReloads > MAX_OVERLOAD_RELOADS) fail('overload');
      else void open();
    }

    async function open() {
      teardown();
      let tok: TokenResponse;
      try {
        const body: Record<string, unknown> =
          kind === 'page' ? { kind, origin, page } : { kind, origin, widget_type: widgetType, capability_ids: caps };
        tok = await request<TokenResponse>('POST', '/sandbox/tokens', body);
      } catch (e) {
        fail(e instanceof Error ? e.message : 'token');
        return;
      }
      if (stopped || failed) return;
      // Built by hand so the sandbox is in place before the first navigation.
      const f = document.createElement('iframe');
      f.setAttribute('sandbox', 'allow-scripts');
      f.setAttribute('referrerpolicy', 'no-referrer');
      f.setAttribute('title', element);
      let loads = 0;
      f.addEventListener('load', () => {
        if (frame !== f) return;
        // A second load is the frame navigating itself away: whatever
        // it loaded gets no port.
        if (++loads > 1) {
          fail('frame navigated');
          return;
        }
        const win = f.contentWindow;
        if (!win) return;
        const channel = new MessageChannel();
        bridge = createBridge(channel.port1, handlers, { onOverload });
        win.postMessage(
          {
            type: INIT_TYPE,
            kind,
            script,
            element,
            lang: $locale,
            theme: currentTheme(),
            ...(kind === 'page' ? { messages: sanitizeCatalog(untrack(() => messages)) } : {})
          },
          '*',
          [channel.port2]
        );
        // States first: the widget finds them when it is mounted with its props.
        hostChanged();
        pushProps();
        readyTimer = setTimeout(() => fail('timeout'), READY_TIMEOUT_MS);
      });
      f.src = `${tok.base_url}frame.html`;
      frame = f;
      target.replaceChildren(f);
      refreshTimer = setTimeout(() => void open(), refreshDelay(tok));
    }

    void open();
    return {
      stop() {
        stopped = true;
        externalAsk?.answer(false);
        teardown();
      },
      pushProps,
      pushTheme,
      hostChanged
    };
  }

  $effect(() => {
    const target = container;
    // What the token stands for; any change means a new frame.
    void [kind, origin, script, element, page, widgetType];
    const caps = JSON.parse(capKey) as string[];
    if (!target) return;
    const s = untrack(() => startSession(target, caps));
    session = s;
    return () => {
      s.stop();
      if (session === s) session = null;
    };
  });

  $effect(() => {
    void propsJSON;
    session?.pushProps();
  });

  // Only a new host re-sends the states (not the states it reads).
  $effect(() => {
    void host;
    untrack(() => session?.hostChanged());
  });

  // Theme changes: the scheme (data-theme on <html>, or the system's in
  // "auto") and the language.
  $effect(() => {
    void $locale;
    session?.pushTheme();
  });
  const observer = typeof MutationObserver === 'function' ? new MutationObserver(() => session?.pushTheme()) : null;
  observer?.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'class', 'style'] });
  const media = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null;
  const onScheme = () => session?.pushTheme();
  media?.addEventListener?.('change', onScheme);
  onDestroy(() => {
    observer?.disconnect();
    media?.removeEventListener?.('change', onScheme);
  });
</script>

<div
  class="sandbox-frame"
  class:page={kind === 'page'}
  style:height={kind === 'page' && pageHeight !== null ? `${pageHeight}px` : null}
  bind:this={container}
></div>

{#if externalAsk}
  {@const ask = externalAsk}
  <Dialog title={t('sandbox.external_title')} oncancel={() => ask.answer(false)}>
    <p>{t('sandbox.external_question', { host: ask.host })}</p>
    <p class="external-url">{ask.url}</p>
    <div class="actions">
      <button type="button" class="secondary" onclick={() => ask.answer(false)}>{t('common.cancel')}</button>
      <button type="button" onclick={() => ask.answer(true)}>{t('sandbox.external_open')}</button>
    </div>
  </Dialog>
{/if}

<style>
  .external-url {
    overflow-wrap: anywhere;
    font-size: 0.85rem;
    color: var(--color-text-muted);
  }
  .sandbox-frame {
    height: 100%;
    min-width: 0;
    min-height: 0;
  }
  .sandbox-frame.page {
    height: auto;
    min-height: 4rem;
  }
  .sandbox-frame > :global(iframe) {
    display: block;
    width: 100%;
    height: 100%;
    border: 0;
  }
  .sandbox-frame.page > :global(iframe) {
    min-height: 4rem;
  }
</style>
