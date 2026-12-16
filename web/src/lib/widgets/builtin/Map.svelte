<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { mdiCellphone, mdiClose, mdiFitToScreenOutline, mdiHomeOutline, mdiMinus, mdiPlus } from '@mdi/js';
  import type { Circle, LayerGroup, LeafletKeyboardEvent, Map as LMap, Marker } from 'leaflet';
  import { request } from '$lib/api';
  import { now } from '$lib/calendar/store.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { createCapabilityWatcher } from '$lib/live';
  import { app } from '$lib/stores/app';
  import { states } from '$lib/ws';
  import { addBaseMap, isDark, watchDark, type BaseMap, type BaseMode } from '$lib/map/basemap';
  import { locale } from '$lib/i18n';
  import { loadLeaflet, type Leaflet } from '$lib/map/leaflet';
  import { ageParts, boundsOf, inZone, mapEntries, sameFix, zoneColor, type MapConfig, type MapEntry, type MapZone } from '$lib/map/mapdata';
  import { markerElement, zoneLabelElement } from '$lib/map/mapdom';
  import { zoneIconPath } from '$lib/zones';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { shows } from '../display';
  import { sinceText, visibleCaps } from '../home-data';

  /**
   * `map` (Karte): where the people and devices with a location are and where
   * the zones are, on an OpenStreetMap map (a vector map drawn in the browser,
   * or image tiles as the fallback; both come through the core's own tile
   * proxy, never from another server). Left (above on phones) a list
   * of people, devices and zones: it is the text alternative of the map, a
   * tap flies to the place and opens its details. Only locations of
   * capabilities the viewer may see are shown (the device list is already
   * filtered); the zone of a person is the one the core worked out.
   * Config (all optional): `show_list` (default true), `start` ("all" | "home"),
   * `show_persons`, `show_zones` (default true), `show_devices` (default: only
   * while no person exists).
   */
  let { config, host }: WidgetProps = $props();

  const t = (key: string, params?: Record<string, string | number>) => host.t(`widgets.map.${key}`, params);

  // ------------------------------------------------------------ data
  let mapConfig = $state<MapConfig | null>(null);
  let configFailed = $state(false);
  onMount(() => {
    const ctl = new AbortController();
    request<MapConfig>('GET', '/map/config', undefined, { signal: ctl.signal })
      .then((c) => (mapConfig = c))
      .catch(() => {
        if (!ctl.signal.aborted) configFailed = true;
      });
    return () => ctl.abort();
  });

  const entries = $derived(mapEntries($deviceSource.devices, (id) => $states.get(id), $now));
  const persons = $derived(entries.filter((e) => e.kind === 'person'));
  const devs = $derived(entries.filter((e) => e.kind === 'device'));
  const zones = $derived(
    [...(mapConfig?.zones ?? [])].sort(
      (a, b) => Number(b.id === 'home') - Number(a.id === 'home') || zoneName(a).localeCompare(zoneName(b), undefined, { sensitivity: 'base', numeric: true }) || a.id.localeCompare(b.id)
    )
  );
  const zoneName = (z: MapZone) => (z.id === 'home' ? t('home') : z.name);
  const isAdmin = $derived($app.me?.is_admin === true && $app.me?.client?.kiosk !== true);
  const showList = $derived(config.show_list !== false);
  const enabled = $derived(mapConfig?.enabled !== false);

  // Layers: what the config says until the viewer switches one.
  let override = $state<{ persons?: boolean; zones?: boolean; devices?: boolean }>({});
  const layerOn = (k: 'persons' | 'zones' | 'devices'): boolean =>
    override[k] ?? (k === 'devices' ? (config.show_devices === undefined ? persons.length === 0 : config.show_devices === true) : shows(config, `show_${k}`));
  const showPersons = $derived(layerOn('persons'));
  const showZones = $derived(layerOn('zones'));
  const showDevices = $derived(layerOn('devices'));

  type Selection = { kind: 'entry'; key: string } | { kind: 'zone'; id: string } | null;
  let selected = $state<Selection>(null);
  const selectedKey = $derived(selected?.kind === 'entry' ? selected.key : '');
  const selectedId = $derived(selected?.kind === 'zone' ? selected.id : '');
  const selectedEntry = $derived(entries.find((e) => e.key === selectedKey) ?? null);
  const selectedZone = $derived(zones.find((z) => z.id === selectedId) ?? null);

  const hasContent = $derived(entries.some((e) => e.fix) || zones.length > 0);

  // ------------------------------------------------------------ texts
  const at = $derived(new Date($now));
  const ago = (e: MapEntry): string => {
    if (!e.fix) return '';
    const p = ageParts($now - e.fix.at);
    return p[0] === 'now' ? t('ago_now') : t(`ago_${p[0]}`, { n: p[1] });
  };
  /** "Zuhause · seit 17:42", "zuletzt vor 3 Std." or "Kein Standort". */
  const subtitle = (e: MapEntry): string => {
    if (!e.fix) return t('no_location');
    if (e.stale) return t('last', { when: ago(e) });
    const since = e.zoneId ? sinceText(e.since, at, host.t) : '';
    return [e.zoneLabel, since ? since : ago(e)].filter(Boolean).join(' · ');
  };
  const peopleIn = (z: MapZone) => inZone(entries, z.id);
  const peopleText = (z: MapZone): string => {
    const n = peopleIn(z).length;
    return n === 0 ? t('nobody') : n === 1 ? t('people_one') : t('people_n', { n });
  };

  // ------------------------------------------------------------ the map
  let canvas = $state<HTMLDivElement>();
  let L: Leaflet | null = null;
  let map: LMap | null = null;
  let ready = $state(false);
  let loadFailed = $state(false);
  let tileProblem = $state(false);
  let base: BaseMap | null = null;
  let baseFor = '';
  let baseMode = $state<BaseMode>('vector');
  let dark = $state(false);
  let fitted = false;
  const reduced = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

  const groups: { persons?: LayerGroup; devices?: LayerGroup; zones?: LayerGroup } = {};
  const markers = new Map<string, { marker: Marker; ring: Circle | null; group: 'persons' | 'devices'; fix: MapEntry['fix']; sig: string; color: string }>();
  let zoneLayers = new Map<string, { circle: Circle; sig: string }>();

  const paint = (layer: Circle, color: string, fill: number, dashed: boolean, weight: number) => {
    const el = layer.getElement() as SVGElement | undefined;
    if (!el) return;
    el.style.stroke = color;
    el.style.fill = color;
    el.style.fillOpacity = String(fill);
    el.style.strokeWidth = String(weight);
    el.style.strokeDasharray = dashed ? '6 5' : 'none';
  };

  onMount(() => {
    let disposed = false;
    let ro: ResizeObserver | null = null;
    let stopTheme: (() => void) | null = null;
    loadLeaflet()
      .then((lib) => {
        if (disposed || !canvas) return;
        L = lib;
        const m = lib.map(canvas, {
          zoomControl: false,
          attributionControl: false,
          minZoom: 2,
          maxZoom: 19,
          zoomSnap: 1,
          worldCopyJump: false,
          fadeAnimation: !reduced(),
          zoomAnimation: !reduced(),
          markerZoomAnimation: !reduced(),
          // Taps on a marker are not drags.
          tapTolerance: 15
        }).setView([51.16, 10.45], 5);
        m.on('click', () => (selected = null));
        groups.zones = lib.layerGroup();
        groups.persons = lib.layerGroup();
        groups.devices = lib.layerGroup();
        map = m;
        ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => map?.invalidateSize({ animate: false }));
        ro?.observe(canvas);
        dark = isDark();
        stopTheme = watchDark((d) => (dark = d));
        ready = true;
      })
      .catch(() => (loadFailed = true));
    return () => {
      disposed = true;
      ro?.disconnect();
      stopTheme?.();
      base?.remove();
      base = null;
      baseFor = '';
      map?.remove();
      map = null;
      markers.clear();
      zoneLayers = new Map();
      ready = false;
    };
  });

  // The background follows the config: vector map or image tiles, on or off.
  $effect(() => {
    if (!ready || !map || !L) return;
    const on = mapConfig !== null && mapConfig.enabled;
    const key = on ? `${mapConfig?.vector === true}|${mapConfig?.tiles}` : '';
    untrack(() => {
      if (key === baseFor) return;
      baseFor = key;
      base?.remove();
      base = null;
      tileProblem = false;
      if (!on || !map || !L || !mapConfig) return;
      baseMode = mapConfig.vector === true ? 'vector' : 'raster';
      base = addBaseMap(L, map, {
        vector: mapConfig.vector === true,
        rasterUrl: mapConfig.tiles,
        dark,
        language: $locale,
        reducedMotion: reduced(),
        onMode: (m) => (baseMode = m),
        onTileProblem: (p) => (tileProblem = p)
      });
    });
  });
  // Theme and label language of the vector map.
  $effect(() => {
    const d = dark;
    const lang = $locale;
    untrack(() => base?.setLook(d, lang));
  });

  // Layers on and off.
  $effect(() => {
    if (!ready || !map) return;
    const want = { zones: showZones, persons: showPersons, devices: showDevices };
    untrack(() => {
      for (const k of ['zones', 'persons', 'devices'] as const) {
        const g = groups[k];
        if (!g || !map) continue;
        if (want[k] && !map.hasLayer(g)) {
          g.addTo(map);
          if (k === 'zones') repaintZones();
          else repaintMarkers(k);
        }
        if (!want[k] && map.hasLayer(g)) map.removeLayer(g);
      }
    });
  });

  const repaintZones = () => {
    for (const [id, z] of zoneLayers) {
      const zone = zones.find((x) => x.id === id);
      if (zone) paint(z.circle, zoneColor(zone), id === selectedId ? 0.28 : 0.14, true, id === selectedId ? 3 : 2);
    }
  };
  const repaintMarkers = (g: 'persons' | 'devices') => {
    for (const m of markers.values()) if (m.group === g && m.ring) paint(m.ring, m.color, 0.16, false, 1);
  };

  // Zones as circles with their names.
  $effect(() => {
    if (!ready || !map || !L) return;
    const list = zones;
    void selectedId;
    untrack(() => {
      const lib = L!;
      const keep = new Set<string>();
      for (const z of list) {
        keep.add(z.id);
        const sig = `${z.latitude}|${z.longitude}|${z.radius_m}|${zoneName(z)}`;
        const have = zoneLayers.get(z.id);
        let circle = have?.circle;
        if (!circle || have!.sig !== sig) {
          have?.circle.remove();
          circle = lib.circle([z.latitude, z.longitude], { radius: z.radius_m, interactive: false, className: 'hs-zone' });
          circle.bindTooltip(zoneLabelElement(zoneName(z), zoneColor(z)), { permanent: true, direction: 'center', className: 'hs-zone-tip', interactive: false });
          zoneLayers.set(z.id, { circle, sig });
          groups.zones?.addLayer(circle);
        }
        paint(circle, zoneColor(z), z.id === selectedId ? 0.28 : 0.14, true, z.id === selectedId ? 3 : 2);
      }
      for (const [id, v] of zoneLayers) {
        if (!keep.has(id)) {
          v.circle.remove();
          groups.zones?.removeLayer(v.circle);
          zoneLayers.delete(id);
        }
      }
    });
  });

  // People and devices: a marker moves only for a new report.
  $effect(() => {
    if (!ready || !map || !L) return;
    const list = entries;
    const sel = selectedKey;
    untrack(() => {
      const lib = L!;
      const keep = new Set<string>();
      for (const e of list) {
        if (!e.fix) continue;
        keep.add(e.key);
        const group = e.kind === 'person' ? 'persons' : 'devices';
        const label = markerLabel(e);
        const sig = `${e.name}|${e.initials}|${e.color}|${e.stale}|${sel === e.key}|${label}`;
        let rec = markers.get(e.key);
        if (!rec) {
          const marker = lib.marker([e.fix.lat, e.fix.lon], {
            icon: lib.divIcon({ html: markerElement(e, sel === e.key), className: 'hs-marker-wrap', iconSize: [40, 40], iconAnchor: [20, 20] }),
            keyboard: true,
            title: label,
            riseOnHover: true,
            zIndexOffset: e.kind === 'person' ? 1000 : 0
          });
          marker.on('click', () => choose(e.key));
          // Leaflet turns Enter into a click only for popups: a marker without one gets the keys here (Enter, Space).
          marker.on('keypress', (ev: LeafletKeyboardEvent) => {
            const code = ev.originalEvent.keyCode;
            if (code === 13 || code === 32) {
              ev.originalEvent.preventDefault();
              choose(e.key);
            }
          });
          const ring = e.fix.accuracy ? lib.circle([e.fix.lat, e.fix.lon], { radius: e.fix.accuracy, interactive: false, className: 'hs-accuracy' }) : null;
          groups[group]?.addLayer(marker);
          if (ring) groups[group]?.addLayer(ring);
          rec = { marker, ring, group, fix: e.fix, sig, color: e.color };
          markers.set(e.key, rec);
          if (ring) paint(ring, e.color, 0.16, false, 1);
          marker.getElement()?.setAttribute('aria-label', label);
          continue;
        }
        if (!sameFix(rec.fix, e.fix)) {
          rec.marker.setLatLng([e.fix.lat, e.fix.lon]);
          if (e.fix.accuracy) {
            if (rec.ring) {
              rec.ring.setLatLng([e.fix.lat, e.fix.lon]);
              rec.ring.setRadius(e.fix.accuracy);
            } else {
              rec.ring = lib.circle([e.fix.lat, e.fix.lon], { radius: e.fix.accuracy, interactive: false, className: 'hs-accuracy' });
              groups[group]?.addLayer(rec.ring);
              paint(rec.ring, e.color, 0.16, false, 1);
            }
          } else if (rec.ring) {
            groups[group]?.removeLayer(rec.ring);
            rec.ring = null;
          }
          rec.fix = e.fix;
        }
        if (rec.sig !== sig) {
          rec.marker.setIcon(lib.divIcon({ html: markerElement(e, sel === e.key), className: 'hs-marker-wrap', iconSize: [40, 40], iconAnchor: [20, 20] }));
          rec.marker.options.title = label;
          rec.marker.getElement()?.setAttribute('title', label);
          rec.marker.getElement()?.setAttribute('aria-label', label);
          rec.sig = sig;
          rec.color = e.color;
        }
      }
      for (const [key, rec] of markers) {
        if (keep.has(key)) continue;
        groups[rec.group]?.removeLayer(rec.marker);
        if (rec.ring) groups[rec.group]?.removeLayer(rec.ring);
        markers.delete(key);
      }
    });
  });

  const markerLabel = (e: MapEntry) => `${e.name}${e.zoneLabel ? ', ' + e.zoneLabel : ''}${e.stale ? ', ' + t('stale') : ''}`;

  // The first view once the data is there: everything, or the home.
  $effect(() => {
    if (!ready || fitted || !$deviceSource.loaded || !(mapConfig || configFailed)) return;
    untrack(() => {
      fitted = true;
      const home = zones.find((z) => z.id === 'home') ?? zones.find((z) => z.is_home);
      if (config.start === 'home' && home) focusZone(home, false);
      else fitAll(false);
    });
  });

  // ------------------------------------------------------------ actions
  function visiblePoints() {
    const pts: { lat: number; lon: number; radiusM?: number }[] = [];
    if (showPersons) for (const e of persons) if (e.fix) pts.push({ lat: e.fix.lat, lon: e.fix.lon });
    if (showDevices) for (const e of devs) if (e.fix) pts.push({ lat: e.fix.lat, lon: e.fix.lon });
    if (showZones) for (const z of zones) pts.push({ lat: z.latitude, lon: z.longitude, radiusM: z.radius_m });
    return pts;
  }
  function fitAll(animate = true) {
    if (!map) return;
    const b = boundsOf(visiblePoints());
    if (b) map.fitBounds(b, { padding: [40, 40], maxZoom: 16, animate: animate && !reduced() });
  }
  function focusZone(z: MapZone, animate = true) {
    const b = boundsOf([{ lat: z.latitude, lon: z.longitude, radiusM: z.radius_m }]);
    if (map && b) map.fitBounds(b, { padding: [40, 40], maxZoom: 17, animate: animate && !reduced() });
  }
  function focusEntry(e: MapEntry) {
    if (!map || !e.fix) return;
    const target: [number, number] = [e.fix.lat, e.fix.lon];
    const zoom = Math.max(map.getZoom(), 15);
    if (reduced()) map.setView(target, zoom, { animate: false });
    else map.flyTo(target, zoom, { duration: 0.8 });
  }
  /** A marker was activated (tap, Enter). */
  function choose(key: string) {
    selected = { kind: 'entry', key };
  }
  /** A list row was activated: show the place and open its details. */
  function pickEntry(e: MapEntry) {
    selected = { kind: 'entry', key: e.key };
    // A layer that is off would show nothing: switch it on for the pick.
    const layer = e.kind === 'person' ? 'persons' : 'devices';
    if (!layerOn(layer)) override = { ...override, [layer]: true };
    focusEntry(e);
  }
  function pickZone(z: MapZone) {
    selected = { kind: 'zone', id: z.id };
    if (!layerOn('zones')) override = { ...override, zones: true };
    focusZone(z);
  }
  function toggle(k: 'persons' | 'zones' | 'devices') {
    override = { ...override, [k]: !layerOn(k) };
  }
  function onKey(ev: KeyboardEvent) {
    if (ev.key === 'Escape' && selected) {
      ev.stopPropagation();
      selected = null;
    }
  }

  // Live states of what the map shows.
  const watcher = createCapabilityWatcher();
  $effect(() =>
    watcher.set(
      visibleCaps($deviceSource.devices)
        .filter(({ cap }) => cap.key === 'location' || cap.key === 'zone' || cap.display_type === 'presence')
        .map(({ cap }) => cap.id)
    )
  );
  onMount(() => () => watcher.stop());

  const attribution = $derived(mapConfig?.attribution ?? '');
  const osmLink = $derived(/openstreetmap/i.test(attribution));
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="map-widget" class:with-list={showList} onkeydown={onKey}>
  {#if showList}
    <aside class="list" aria-label={t('list_label')}>
      {#if !$deviceSource.loaded}
        <p class="meta" role="status">{host.t('common.loading')}</p>
      {:else}
        <section aria-labelledby="map-persons">
          <h3 id="map-persons">{t('persons')}</h3>
          {#if persons.length === 0}
            <p class="meta">{t('no_persons')}</p>
          {:else}
            <ul>
              {#each persons as e (e.key)}
                <li>
                  {#if e.fix}
                    <button type="button" class="row" class:on={selectedEntry?.key === e.key} class:stale={e.stale} aria-current={selectedEntry?.key === e.key ? 'true' : undefined} onclick={() => pickEntry(e)}>
                      <span class="avatar" style:--marker={e.color} aria-hidden="true">{e.initials}</span>
                      <span class="who"><span class="name">{e.name}</span><span class="meta">{subtitle(e)}</span></span>
                    </button>
                  {:else}
                    <div class="row plain stale">
                      <span class="avatar" style:--marker={e.color} aria-hidden="true">{e.initials}</span>
                      <span class="who"><span class="name">{e.name}</span><span class="meta">{subtitle(e)}</span></span>
                    </div>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
        </section>
        {#if devs.length > 0}
          <section aria-labelledby="map-devices">
            <h3 id="map-devices">{t('devices')}</h3>
            <ul>
              {#each devs as e (e.key)}
                <li>
                  <button type="button" class="row" class:on={selectedEntry?.key === e.key} class:stale={e.stale} aria-current={selectedEntry?.key === e.key ? 'true' : undefined} onclick={() => pickEntry(e)}>
                    <span class="avatar device" style:--marker={e.color} aria-hidden="true"><Icon path={mdiCellphone} size="1.1em" /></span>
                    <span class="who"><span class="name">{e.name}</span><span class="meta">{subtitle(e)}</span></span>
                  </button>
                </li>
              {/each}
            </ul>
          </section>
        {/if}
        <section aria-labelledby="map-zones">
          <h3 id="map-zones">{t('zones')}</h3>
          {#if zones.length === 0}
            <p class="meta">{t('no_zones')}</p>
          {:else}
            <ul>
              {#each zones as z (z.id)}
                <li>
                  <button type="button" class="row" class:on={selectedZone?.id === z.id} aria-current={selectedZone?.id === z.id ? 'true' : undefined} onclick={() => pickZone(z)}>
                    <span class="avatar zone" style:--marker={zoneColor(z)} aria-hidden="true"><Icon path={z.id === 'home' ? mdiHomeOutline : zoneIconPath(z.icon)} size="1.1em" /></span>
                    <span class="who"><span class="name">{zoneName(z)}</span><span class="meta">{peopleText(z)}</span></span>
                  </button>
                </li>
              {/each}
            </ul>
          {/if}
        </section>
        {#if isAdmin}
          <a class="edit-zones" href="/admin/areas/zones">{t('edit_zones')}</a>
        {/if}
      {/if}
    </aside>
  {/if}

  <div class="stage">
    <div class="canvas" class:dim={baseMode === 'raster' && mapConfig?.vector === true} bind:this={canvas} role="region" aria-label={t('map_label')}></div>

    <div class="zoom" role="group" aria-label={t('zoom')}>
      <button type="button" aria-label={t('zoom_in')} title={t('zoom_in')} onclick={() => map?.zoomIn()}><Icon path={mdiPlus} /></button>
      <button type="button" aria-label={t('zoom_out')} title={t('zoom_out')} onclick={() => map?.zoomOut()}><Icon path={mdiMinus} /></button>
      <button type="button" aria-label={t('fit')} title={t('fit')} onclick={() => fitAll()}><Icon path={mdiFitToScreenOutline} /></button>
    </div>

    <div class="layers" role="group" aria-label={t('layers')}>
      <button type="button" class="chip" aria-pressed={showPersons} onclick={() => toggle('persons')}>{t('persons')}</button>
      <button type="button" class="chip" aria-pressed={showZones} onclick={() => toggle('zones')}>{t('zones')}</button>
      {#if devs.length > 0}
        <button type="button" class="chip" aria-pressed={showDevices} onclick={() => toggle('devices')}>{t('devices')}</button>
      {/if}
    </div>

    {#if loadFailed}
      <p class="notice" role="status">{t('load_failed')}</p>
    {:else if mapConfig && !enabled}
      <p class="notice" role="status">{t('off')}</p>
    {:else if tileProblem || configFailed}
      <p class="notice" role="status">{t('tiles_unavailable')}</p>
    {:else if $deviceSource.loaded && !hasContent && mapConfig}
      <div class="notice empty" role="status">
        <strong>{t('empty_title')}</strong>
        <span>{t('empty_text')}</span>
      </div>
    {/if}

    {#if selectedEntry || selectedZone}
      <div class="info" role="status" aria-live="polite">
        <button type="button" class="close" aria-label={t('close')} title={t('close')} onclick={() => (selected = null)}><Icon path={mdiClose} size="1.1em" /></button>
        {#if selectedEntry}
          {@const e = selectedEntry}
          <strong class="title">{e.name}</strong>
          <dl>
            {#if e.deviceName && e.deviceName !== e.name}<div><dt>{t('device')}</dt><dd>{e.deviceName}</dd></div>{/if}
            {#if e.zoneLabel && !e.stale}
              <div><dt>{t('zone')}</dt><dd>{[e.zoneLabel, sinceText(e.since, at, host.t)].filter(Boolean).join(' · ')}</dd></div>
            {/if}
            <div><dt>{t('reported')}</dt><dd>{e.stale ? `${ago(e)} · ${t('stale')}` : ago(e)}</dd></div>
            {#if e.fix?.accuracy != null}<div><dt>{t('accuracy')}</dt><dd>{t('accuracy_value', { m: Math.round(e.fix.accuracy) })}</dd></div>{/if}
          </dl>
        {:else if selectedZone}
          {@const z = selectedZone}
          {@const inside = peopleIn(z)}
          <strong class="title">{zoneName(z)}</strong>
          <dl>
            <div><dt>{t('radius')}</dt><dd>{t('radius_value', { m: z.radius_m })}</dd></div>
            <div><dt>{t('inside')}</dt><dd>{inside.length === 0 ? t('nobody') : inside.map((p) => p.name).join(', ')}</dd></div>
          </dl>
        {/if}
      </div>
    {/if}

    {#if attribution}
      <p class="attribution">
        {#if osmLink}<a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener noreferrer">{attribution}</a>{:else}{attribution}{/if}
      </p>
    {/if}
  </div>
</div>

<style>
  .map-widget {
    height: 100%;
    min-width: 0;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    color: var(--color-text);
  }
  /* Narrow tile (phone): the map on top at a fixed height, the list below. */
  .map-widget.with-list {
    grid-template-rows: min(24rem, 60%) minmax(0, 1fr);
  }
  .stage {
    position: relative;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
    background: var(--color-surface-sunken);
  }
  .canvas {
    position: absolute;
    inset: 0;
    background: var(--color-surface-sunken);
    z-index: 0;
  }
  .list {
    min-height: 0;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    gap: var(--space-3);
    align-content: start;
    background: var(--color-surface);
    border-top: 1px solid var(--color-border);
  }
  h3 {
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-xs);
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
    font-weight: 600;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .row {
    width: 100%;
    min-height: 2.75rem;
    box-sizing: border-box;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-1) var(--space-2);
    border: 1px solid transparent;
    border-radius: var(--radius-m);
    background: transparent;
    color: inherit;
    font: inherit;
    text-align: start;
    cursor: pointer;
  }
  .row.plain {
    cursor: default;
  }
  .row:not(.plain):hover {
    background: var(--color-surface-sunken);
  }
  .row.on {
    background: var(--color-accent-soft);
    border-color: var(--color-accent);
  }
  .row.stale .name {
    color: var(--color-text-muted);
  }
  .avatar {
    flex: none;
    display: grid;
    place-items: center;
    width: 2.25rem;
    height: 2.25rem;
    border-radius: 50%;
    background: var(--marker);
    color: var(--color-tile-icon, #fff);
    font-size: var(--font-size-s);
    font-weight: 700;
  }
  .row.stale .avatar {
    opacity: 0.55;
  }
  .avatar.zone {
    background: transparent;
    color: var(--marker);
    border: 2px dashed var(--marker);
  }
  .who {
    display: grid;
    min-width: 0;
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .who .meta {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .edit-zones {
    justify-self: start;
    min-height: 2.75rem;
    display: inline-flex;
    align-items: center;
    padding: 0 var(--space-2);
    font-size: var(--font-size-s);
  }

  /* Controls over the map. */
  .zoom {
    position: absolute;
    top: var(--space-3);
    left: var(--space-3);
    z-index: 800;
    display: grid;
    gap: var(--space-1);
  }
  .zoom button {
    width: 2.75rem;
    height: 2.75rem;
    display: grid;
    place-items: center;
    padding: 0;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    color: var(--color-text);
    box-shadow: var(--shadow-2);
    cursor: pointer;
  }
  .layers {
    position: absolute;
    top: var(--space-3);
    right: var(--space-3);
    z-index: 800;
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--space-1);
    max-width: calc(100% - 5rem);
  }
  .chip {
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    color: var(--color-text);
    font: inherit;
    font-size: var(--font-size-s);
    font-weight: 600;
    box-shadow: var(--shadow-2);
    cursor: pointer;
  }
  .chip[aria-pressed='true'] {
    background: var(--color-accent);
    border-color: transparent;
    color: var(--color-accent-text);
  }
  .zoom button:focus-visible,
  .chip:focus-visible,
  .row:focus-visible,
  .close:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  /* Very small tile: just the zoom buttons. */
  @container tile (max-width: 17rem) {
    .layers {
      display: none;
    }
  }
  @container tile (max-height: 14rem) {
    .zoom button:nth-child(3) {
      display: none;
    }
  }

  .notice {
    position: absolute;
    left: 50%;
    top: var(--space-3);
    transform: translateX(-50%);
    z-index: 790;
    margin: 0;
    max-width: min(26rem, calc(100% - 9rem));
    padding: var(--space-1) var(--space-3);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    box-shadow: var(--shadow-2);
    font-size: var(--font-size-s);
    text-align: center;
    pointer-events: none;
  }
  .notice.empty {
    top: 50%;
    transform: translate(-50%, -50%);
    display: grid;
    gap: var(--space-1);
    padding: var(--space-3);
    max-width: min(22rem, calc(100% - 2rem));
  }
  @container tile (max-width: 20rem) {
    .notice {
      top: auto;
      bottom: 2rem;
      max-width: calc(100% - 1rem);
    }
    .notice.empty {
      display: none;
    }
  }
  .info {
    position: absolute;
    left: var(--space-3);
    bottom: 1.75rem;
    z-index: 810;
    width: min(19rem, calc(100% - 1.5rem));
    box-sizing: border-box;
    padding: var(--space-3);
    padding-inline-end: 3rem;
    border-radius: var(--radius-l);
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-2);
    font-size: var(--font-size-s);
  }
  .info .title {
    font-size: var(--font-size-m);
  }
  .info dl {
    margin: var(--space-1) 0 0;
    display: grid;
    gap: 0.125rem;
  }
  .info dl > div {
    display: flex;
    gap: var(--space-2);
  }
  .info dt {
    color: var(--color-text-muted);
    min-width: 4.5rem;
  }
  .info dd {
    margin: 0;
  }
  .close {
    position: absolute;
    top: 0;
    right: 0;
    width: 2.75rem;
    height: 2.75rem;
    display: grid;
    place-items: center;
    border: 0;
    background: transparent;
    color: var(--color-text-muted);
    border-radius: var(--radius-m);
    cursor: pointer;
  }
  .attribution {
    position: absolute;
    right: 0.375rem;
    bottom: 0.25rem;
    z-index: 800;
    margin: 0;
    padding: 0 var(--space-1);
    border-radius: var(--radius-s, 6px);
    font-size: 0.6875rem;
    color: var(--color-text-muted);
    background: color-mix(in srgb, var(--color-surface-raised) 82%, transparent);
  }
  .attribution a {
    color: inherit;
  }

  /* Narrow tile (phone): the map comes first (on top), the list below. */
  .stage {
    order: -1;
  }
  /* Small tile: the map alone. */
  @container tile (max-height: 28rem) and (max-width: 39.99rem) {
    .map-widget.with-list {
      grid-template-rows: minmax(0, 1fr);
    }
    .list {
      display: none;
    }
  }
  /* Wide tile: list on the left, map on the right. */
  @container tile (min-width: 40rem) {
    .map-widget.with-list {
      grid-template-columns: 19rem minmax(0, 1fr);
      grid-template-rows: minmax(0, 1fr);
    }
    .stage {
      order: 1;
    }
    .list {
      border-right: 1px solid var(--color-border);
      border-top: 0;
    }
  }

  /* Leaflet's own elements are created outside Svelte. */
  .canvas :global(.leaflet-container) {
    font: inherit;
    background: var(--color-surface-sunken);
  }
  .canvas :global(.hs-marker-wrap) {
    background: none;
    border: 0;
  }
  .canvas :global(.hs-marker) {
    width: 2.25rem;
    height: 2.25rem;
    margin: 0.25rem;
    border-radius: 50%;
    display: grid;
    place-items: center;
    background: var(--marker);
    color: var(--color-tile-icon, #fff);
    border: 3px solid var(--color-surface-raised);
    box-shadow: 0 1px 6px rgba(0, 0, 0, 0.35);
    font: 700 0.75rem/1 var(--font-sans, system-ui);
    box-sizing: border-box;
  }
  .canvas :global(.hs-marker.device) {
    width: 1.75rem;
    height: 1.75rem;
    margin: 0.5rem;
  }
  .canvas :global(.hs-marker svg) {
    width: 1rem;
    height: 1rem;
  }
  .canvas :global(.hs-marker.stale) {
    opacity: 0.55;
    filter: grayscale(0.7);
  }
  .canvas :global(.hs-marker.selected) {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .canvas :global(.leaflet-marker-icon:focus-visible .hs-marker) {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .canvas :global(.leaflet-marker-icon:focus) {
    outline: none;
  }
  .canvas :global(.hs-zone-tip) {
    background: transparent;
    border: 0;
    box-shadow: none;
    padding: 0;
  }
  .canvas :global(.hs-zone-tip::before) {
    display: none;
  }
  .canvas :global(.hs-zone-name) {
    display: inline-block;
    padding: 0 0.375rem;
    border-radius: 6px;
    font-size: 0.75rem;
    font-weight: 700;
    color: var(--zone);
    background: color-mix(in srgb, var(--color-surface-raised) 80%, transparent);
    white-space: nowrap;
    transform: translateY(1.25rem);
  }
  .canvas :global(.leaflet-container:focus-visible) {
    outline: 2px solid var(--color-focus);
    outline-offset: -2px;
  }
  /* Dark theme, image tiles as the fallback of the vector map: darkened on the
     tile layer only (the markers and controls come from the tokens). The vector
     map has a dark palette of its own, an image map of the administrator's own
     tile server is shown as it is. */
  :global(:root[data-theme='dark']) .canvas.dim :global(.leaflet-tile-pane) {
    filter: invert(1) grayscale(1) sepia(0.5) hue-rotate(190deg) saturate(1.2) brightness(0.62) contrast(1.15);
  }
  @media (prefers-color-scheme: dark) {
    :global(:root:not([data-theme='light'])) .canvas.dim :global(.leaflet-tile-pane) {
      filter: invert(1) grayscale(1) sepia(0.5) hue-rotate(190deg) saturate(1.2) brightness(0.62) contrast(1.15);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .canvas :global(*) {
      transition: none !important;
      animation: none !important;
    }
  }
</style>
