import { derived, readable, type Readable } from 'svelte/store';
import { loadDevices, type Device } from '$lib/devices';
import { energyRange, loadEnergy, loadPowerTrend, type EnergyData, type PowerTrend, type StatRange } from '$lib/energy';
import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';

export interface EnergySourceDeps {
  loadDevices: () => Promise<Device[]>;
  /** Registers a reload trigger; returns its removal. */
  onChange: (reload: () => void) => () => void;
}

const defaults: EnergySourceDeps = {
  loadDevices,
  onChange(reload) {
    const offs = [onAccessChanged(reload), onReconnected(reload), onDeviceChanged(reload)];
    return () => offs.forEach((off) => off());
  }
};

/**
 * The devices the Energie widgets read (they are bound to no capability, so
 * the widget host has nothing for them): the viewer's own device list, one
 * shared load while at least one widget subscribes, reloaded when access,
 * devices or the connection change. Nothing here goes beyond what the core
 * lets the viewer see.
 */
export function createEnergySource(deps: EnergySourceDeps = defaults): Readable<{ devices: Device[]; loaded: boolean }> {
  return readable<{ devices: Device[]; loaded: boolean }>({ devices: [], loaded: false }, (set) => {
    let seq = 0;
    let last: Device[] = [];
    const load = async () => {
      const my = ++seq;
      const devices = await deps.loadDevices().catch(() => null);
      if (my !== seq) return;
      if (devices) last = devices;
      set({ devices: last, loaded: devices !== null || last.length > 0 });
    };
    void load();
    const off = deps.onChange(() => void load());
    return () => {
      seq++;
      off();
    };
  });
}

/** The device source of the app's Energie widgets. */
export const energySource = createEnergySource();

/** The consumption of the selected range as the widgets show it. */
export type EnergyState = { status: 'loading' } | { status: 'failed' } | { status: 'ready'; data: EnergyData };

/** The statistics change once per compile (every 10 minutes): a reload every 5 is plenty. */
const REFRESH_MS = 5 * 60_000;

export interface EnergyDataDeps {
  load: (range: StatRange, force: boolean) => Promise<EnergyData>;
  onChange: (reload: () => void) => () => void;
}

/**
 * The consumption of the range in `range`, shared by the widgets that
 * subscribe: loaded again when the range, the access, the devices or the
 * connection change. Only the answer for the range chosen last counts.
 */
export function createEnergyData(range: Readable<StatRange> = energyRange, deps: EnergyDataDeps = { load: loadEnergy, onChange: defaults.onChange }, refreshMs = REFRESH_MS): Readable<EnergyState> {
  return derived<Readable<StatRange>, EnergyState>(
    range,
    ($range, set) => {
      let seq = 0;
      const load = (force: boolean) => {
        const my = ++seq;
        deps.load($range, force).then(
          (data) => {
            if (my === seq) set({ status: 'ready', data });
          },
          () => {
            if (my === seq) set({ status: 'failed' });
          }
        );
      };
      set({ status: 'loading' });
      load(false);
      const off = deps.onChange(() => load(true));
      const timer = refreshMs > 0 ? setInterval(() => load(true), refreshMs) : undefined;
      return () => {
        seq++;
        off();
        if (timer) clearInterval(timer);
      };
    },
    { status: 'loading' }
  );
}

/** The consumption data of the app's Energie widgets. */
export const energyData = createEnergyData();

const perRange = new Map<StatRange, Readable<EnergyState>>();

/** The consumption of one fixed range, shared by every widget that asks (one store, one request per range). */
export function energyFor(range: StatRange): Readable<EnergyState> {
  let s = perRange.get(range);
  if (!s) {
    s = createEnergyData(readable<StatRange>(range));
    perRange.set(range, s);
  }
  return s;
}

/** Today's consumption, for the chip in the subheader. */
export const energyToday = energyFor('day');

export type TrendState = { status: 'loading' } | { status: 'failed' } | { status: 'ready'; data: PowerTrend };

/** The power of the last hour for the "Jetzt" card, reloaded every two minutes while shown. */
export const powerTrend: Readable<TrendState> = readable<TrendState>({ status: 'loading' }, (set) => {
  let seq = 0;
  const load = (force: boolean) => {
    const my = ++seq;
    loadPowerTrend(force).then(
      (data) => my === seq && set({ status: 'ready', data }),
      () => my === seq && set({ status: 'failed' })
    );
  };
  load(false);
  const timer = setInterval(() => load(true), 120_000);
  return () => {
    seq++;
    clearInterval(timer);
  };
});
