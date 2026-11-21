import { readable, type Readable } from 'svelte/store';
import { loadDevices, type Device } from '$lib/devices';
import { loadHealth, type HealthReport } from '$lib/health';
import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';

/** What the health widgets show: the report and the device names of its problems. */
export interface HealthData {
  report: HealthReport | null;
  devices: Device[];
  /** true once a load has failed and nothing is known yet. */
  failed: boolean;
}

export interface HealthSourceDeps {
  loadHealth: () => Promise<HealthReport>;
  loadDevices: () => Promise<Device[]>;
  /** Registers a reload trigger; returns its removal. */
  onChange: (reload: () => void) => () => void;
}

const defaults: HealthSourceDeps = {
  loadHealth,
  loadDevices,
  onChange(reload) {
    const offs = [onAccessChanged(reload), onReconnected(reload), onDeviceChanged(reload)];
    return () => offs.forEach((off) => off());
  }
};

/**
 * The data provider of the health widgets (they are bound to no capability,
 * so the widget host has nothing for them). One shared load while at least
 * one widget subscribes, reloaded when access, devices or the connection
 * change. The core filters the report by the viewer's rights (a non-admin
 * sees only problems of devices they may see), and device names come from
 * the viewer's own device list, so nothing foreign is revealed.
 */
export function createHealthSource(deps: HealthSourceDeps = defaults): Readable<HealthData> {
  return readable<HealthData>({ report: null, devices: [], failed: false }, (set) => {
    let seq = 0;
    let current: HealthData = { report: null, devices: [], failed: false };
    const load = async () => {
      const my = ++seq;
      const [report, devices] = await Promise.all([
        deps.loadHealth().catch(() => null),
        deps.loadDevices().catch(() => null)
      ]);
      if (my !== seq) return;
      current = {
        report: report ?? current.report,
        devices: devices ?? current.devices,
        failed: report === null && current.report === null
      };
      set(current);
    };
    void load();
    const off = deps.onChange(() => void load());
    return () => {
      seq++;
      off();
    };
  });
}

/** The health data of the app. */
export const healthSource = createHealthSource();
