import { derived, readable, type Readable } from 'svelte/store';
import { loadDevices, type Device } from '$lib/devices';
import { energyRange, loadEnergy, type EnergyData, type EnergyRange } from '$lib/energy';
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

export interface EnergyDataDeps {
  load: (range: EnergyRange, force: boolean) => Promise<EnergyData>;
  onChange: (reload: () => void) => () => void;
}

/**
 * The consumption of the range in `range`, shared by the widgets that
 * subscribe: loaded again when the range, the access, the devices or the
 * connection change. Only the answer for the range chosen last counts.
 */
export function createEnergyData(range: Readable<EnergyRange> = energyRange, deps: EnergyDataDeps = { load: loadEnergy, onChange: defaults.onChange }): Readable<EnergyState> {
  return derived<Readable<EnergyRange>, EnergyState>(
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
      return () => {
        seq++;
        off();
      };
    },
    { status: 'loading' }
  );
}

/** The consumption data of the app's Energie widgets. */
export const energyData = createEnergyData();

/** Today's consumption, for the chip in the subheader. */
export const energyToday = createEnergyData(readable<EnergyRange>('day'));
