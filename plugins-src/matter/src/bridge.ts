// Bridge between the controller and the core: reports devices, states and
// button events, and runs commands. Listens to the controller's callbacks
// (ControllerListener) and works on plain snapshots, so it is testable with
// a fake controller.
import { ErrUnavailable, PluginError, ReasonNoResponse, TypeEvent, type Device } from "@smarthome/plugin-sdk";
import type { Controller, ControllerListener } from "./controller.js";
import type { EventTranslator, MatterEvent } from "./events.js";
import { LockEventTranslator, RotaryEventTranslator, SwitchEventTranslator } from "./events.js";
import { capabilityState, capId, mapNode, parseCapId, planCommand, type Binding, type Locale, type CommandMemo, type NodeSnapshot } from "./mapping.js";

/** The part of the SDK client the bridge uses. */
export interface Reporter {
  upsertDevice(d: Device): Promise<void>;
  removeDevice(extId: string): Promise<void>;
  stateWithReason(extCapId: string, avail: "available" | "unavailable" | "unknown", reason: string, reported?: object): Promise<void>;
  log(level: "debug" | "info" | "warn" | "error", msg: string): void;
}

/** Where the last reported event numbers are kept (storage.ts StateStore). */
export interface EventStore {
  lastEvent(capId: string): bigint;
  setLastEvent(capId: string, n: bigint): Promise<void>;
  forgetNode(nodeId: string): Promise<void>;
  /** Since when (ms since the epoch) a node waits for its first connection, across restarts. */
  awaitingSince(nodeId: string): number | undefined;
  setAwaitingSince(nodeId: string, since: number | undefined): Promise<void>;
}

interface NodeEntry {
  name: string;
  serial: string;
  bindings: Binding[];
  deviceJson: string;
  memo: Map<string, CommandMemo>;
  translators: Map<string, EventTranslator>;
}

/** Delays for coalescing bursts of matter.js change notifications. */
const structureDelayMs = 150;
const stateDelayMs = 30;
/** Events kept per node until its first sync. */
const maxPendingEvents = 256;
/**
 * How long a node that has not connected yet is reported as unknown rather
 * than unavailable: right after a (re)start every node is still connecting,
 * and reporting them all unavailable would look like a mass outage. The
 * grace runs per node from when it is first reported, is persisted (a plugin
 * restart continues it instead of starting over, so restarts cannot keep a
 * dead node unknown) and always ends in unavailable (no_response). A node
 * whose subscription was lost is unavailable at once.
 */
export const defaultConnectGraceMs = 60_000;

export class Bridge implements ControllerListener {
  private ctrl: Controller | undefined;
  private readonly nodes = new Map<string, NodeEntry>();
  private readonly structureTimers = new Map<string, NodeJS.Timeout>();
  private readonly stateTimers = new Map<string, NodeJS.Timeout>();
  private readonly dirtyEndpoints = new Map<string, Set<number>>();
  private readonly connected = new Map<string, boolean>();
  /** Nodes commissioned before this run: their events are kept until the node is synced. */
  private startupNodes = new Set<string>();
  private readonly pendingEvents = new Map<string, { endpoint: number; event: MatterEvent }[]>();
  /** Nodes seen connected in this run (a later disconnect is a lost subscription). */
  private readonly everConnected = new Set<string>();
  /** Running connect graces per node, and nodes whose grace is over. */
  private readonly graceTimers = new Map<string, NodeJS.Timeout>();
  private readonly graceOver = new Set<string>();
  private closed = false;

  constructor(
    private readonly client: Reporter,
    private readonly store: EventStore,
    private readonly connectGraceMs = defaultConnectGraceMs,
    /** System language of the capability names (Welcome locale). */
    private readonly locale: Locale = "de",
  ) {}

  /**
   * Starts reporting for a controller: every known node is synced. Call it
   * before the controller goes online, so no first report is missed.
   */
  attach(ctrl: Controller): void {
    this.ctrl = ctrl;
    this.startupNodes = new Set(ctrl.nodeIds());
    for (const id of ctrl.nodeIds()) this.syncNode(id);
  }

  /** Stops all timers; nothing is reported afterwards. */
  close(): void {
    this.closed = true;
    // The persisted start of each grace stays: a restart continues it.
    for (const t of [...this.structureTimers.values(), ...this.stateTimers.values(), ...this.graceTimers.values()]) clearTimeout(t);
    this.graceTimers.clear();
    this.structureTimers.clear();
    this.stateTimers.clear();
  }

  /** Name and serial of a reported node (actions use them), undefined before its first sync. */
  nodeInfo(nodeId: string): { name: string; serial: string } | undefined {
    const n = this.nodes.get(nodeId);
    return n ? { name: n.name, serial: n.serial } : undefined;
  }

  // --- controller callbacks ------------------------------------------------

  structureChanged(nodeId: string): void {
    this.schedule(this.structureTimers, nodeId, structureDelayMs, () => this.syncNode(nodeId));
  }

  attributesChanged(nodeId: string, endpoint: number): void {
    if (!this.nodes.has(nodeId)) {
      this.structureChanged(nodeId);
      return;
    }
    let set = this.dirtyEndpoints.get(nodeId);
    if (!set) this.dirtyEndpoints.set(nodeId, (set = new Set()));
    set.add(endpoint);
    this.schedule(this.stateTimers, nodeId, stateDelayMs, () => {
      const eps = this.dirtyEndpoints.get(nodeId);
      this.dirtyEndpoints.delete(nodeId);
      // A bridged device's reachability applies to its child endpoints too.
      const snap = this.ctrl?.snapshot(nodeId);
      const bridgedChanged = [...(eps ?? [])].some((ep) => snap?.endpoints.find((e) => e.number === ep)?.clusters.bridgedDeviceBasicInformation);
      this.reportStates(nodeId, bridgedChanged ? undefined : eps);
    });
  }

  clusterEvent(nodeId: string, endpoint: number, event: MatterEvent): void {
    if (this.closed) return;
    const n = this.nodes.get(nodeId);
    if (!n) {
      // A node of an earlier run whose structure is not known yet (not
      // seeded): keep its events (e.g. presses while the plugin was down)
      // until it is synced; the event numbers make the replay safe. Events of
      // a node being commissioned now (presses from before it was paired)
      // are not reported.
      if (!this.startupNodes.has(nodeId)) return;
      let list = this.pendingEvents.get(nodeId);
      if (!list) this.pendingEvents.set(nodeId, (list = []));
      if (list.length < maxPendingEvents) list.push({ endpoint, event });
      return;
    }
    const lock = event.cluster === "doorLock";
    const id = n.bindings.find((b) => b.endpoint === endpoint && b.type === TypeEvent && (b.kind === "lock_event") === lock)?.capId;
    if (!id) return;
    const t = n.translators.get(id);
    if (!t) return;
    const out = t.translate(event);
    if (!out) return;
    this.store.setLastEvent(id, t.lastNumber).catch((e: unknown) => this.client.log("warn", `saving event number: ${String(e)}`));
    this.send(id, "available", out);
  }

  connectionChanged(nodeId: string, connected: boolean): void {
    if (this.connected.get(nodeId) === true && !connected) this.client.log("info", `node ${nodeId}: subscription lost, reconnecting`);
    this.connected.set(nodeId, connected);
    if (this.nodes.has(nodeId)) this.reportStates(nodeId);
    else this.structureChanged(nodeId);
  }

  nodeRemoved(nodeId: string): void {
    const had = this.nodes.delete(nodeId);
    this.connected.delete(nodeId);
    this.everConnected.delete(nodeId);
    clearTimeout(this.graceTimers.get(nodeId));
    this.graceTimers.delete(nodeId);
    this.graceOver.delete(nodeId);
    this.pendingEvents.delete(nodeId);
    this.startupNodes.delete(nodeId);
    for (const timers of [this.structureTimers, this.stateTimers]) {
      clearTimeout(timers.get(nodeId));
      timers.delete(nodeId);
    }
    this.store.forgetNode(nodeId).catch(() => {});
    if (had && !this.closed) this.client.removeDevice(nodeId).catch((e: unknown) => this.client.log("warn", `removing device ${nodeId}: ${String(e)}`));
  }

  // --- reporting -----------------------------------------------------------

  private schedule(timers: Map<string, NodeJS.Timeout>, nodeId: string, ms: number, f: () => void): void {
    if (this.closed || timers.has(nodeId)) return;
    timers.set(
      nodeId,
      setTimeout(() => {
        timers.delete(nodeId);
        if (!this.closed) f();
      }, ms),
    );
  }

  /** Maps the node again, reports the device if it changed and all its states. */
  syncNode(nodeId: string): void {
    const snap = this.ctrl?.snapshot(nodeId);
    if (!snap || this.closed) return; // not seeded yet; seeded triggers another sync
    const prev = this.nodes.get(nodeId);
    const { device, bindings } = mapNode(snap, undefined, this.locale);
    const json = JSON.stringify(device);
    const entry: NodeEntry = prev ?? { name: "", serial: "", bindings: [], deviceJson: "", memo: new Map(), translators: new Map() };
    entry.name = device.name;
    entry.serial = String(snap.basic.serialNumber ?? "").trim();
    entry.bindings = bindings;
    for (const b of bindings) {
      if (b.type !== TypeEvent) continue;
      if (b.kind === "lock_event") {
        if (!entry.translators.has(b.capId)) entry.translators.set(b.capId, new LockEventTranslator(this.store.lastEvent(b.capId)));
        continue;
      }
      if (b.kind === "rotary") {
        const events = (device.capabilities.find((c) => c.externalId === b.capId)?.attributes?.events ?? []) as string[];
        if (!entry.translators.has(b.capId)) entry.translators.set(b.capId, new RotaryEventTranslator(events[0] ?? "", this.store.lastEvent(b.capId)));
        continue;
      }
      const ep = snap.endpoints.find((e) => e.number === b.endpoint);
      const f = (ep?.clusters.switch?.featureMap ?? {}) as Record<string, unknown>;
      const multi = Boolean(f.momentarySwitchMultiPress);
      const t = entry.translators.get(b.capId);
      if (t instanceof SwitchEventTranslator) t.setMultiPress(multi);
      else entry.translators.set(b.capId, new SwitchEventTranslator(multi, this.store.lastEvent(b.capId)));
    }
    this.nodes.set(nodeId, entry);
    if (json !== entry.deviceJson) {
      entry.deviceJson = json;
      this.client.upsertDevice(device).catch((e: unknown) => this.client.log("warn", `reporting device ${nodeId}: ${String(e)}`));
    }
    this.reportStates(nodeId);
    const pending = this.pendingEvents.get(nodeId);
    this.pendingEvents.delete(nodeId);
    for (const p of pending ?? []) this.clusterEvent(nodeId, p.endpoint, p.event);
  }

  /** Reports the states (and availability) of a node's capabilities, optionally only of some endpoints. */
  private reportStates(nodeId: string, endpoints?: Set<number>): void {
    const n = this.nodes.get(nodeId);
    const ctrl = this.ctrl;
    if (!n || !ctrl || this.closed) return;
    const connected = ctrl.isConnected(nodeId);
    if (connected) this.connectedNow(nodeId);
    // Not connected (yet): unknown while the node may still be connecting
    // after the start, unavailable once its subscription was lost or its
    // grace is over.
    const lost = !connected && (this.everConnected.has(nodeId) || this.graceExpired(nodeId));
    const snap = ctrl.snapshot(nodeId);
    for (const b of n.bindings) {
      if (endpoints && !endpoints.has(b.endpoint)) continue;
      if (!connected) {
        if (lost) this.send(b.capId, "unavailable", undefined, ReasonNoResponse);
        else this.send(b.capId, "unknown", undefined);
        continue;
      }
      if (snap && unreachable(snap, b.endpoint)) {
        // A bridged device the bridge reports unreachable: the bridge is
        // connected, the device is not (its cached state is stale).
        this.send(b.capId, "unavailable", undefined, ReasonNoResponse);
        continue;
      }
      if (b.type === TypeEvent) {
        if (!endpoints) this.send(b.capId, "available", undefined);
        continue;
      }
      const clusters = snap?.endpoints.find((e) => e.number === b.endpoint)?.clusters ?? {};
      this.send(b.capId, "available", capabilityState(b, clusters, n.memo.get(b.capId)));
    }
  }

  /** A node is connected: its grace is no longer needed. */
  private connectedNow(nodeId: string): void {
    this.everConnected.add(nodeId);
    clearTimeout(this.graceTimers.get(nodeId));
    this.graceTimers.delete(nodeId);
    if (this.store.awaitingSince(nodeId) !== undefined) {
      this.store.setAwaitingSince(nodeId, undefined).catch((e: unknown) => this.client.log("warn", `saving node state: ${String(e)}`));
    }
  }

  /**
   * Whether the node's connect grace is over; starts it (persisted) on the
   * first call and arms the timer that reports the node unavailable when it
   * ends.
   */
  private graceExpired(nodeId: string): boolean {
    if (this.graceOver.has(nodeId)) return true;
    const now = Date.now();
    let since = this.store.awaitingSince(nodeId);
    if (since === undefined || since > now) {
      since = now;
      this.store.setAwaitingSince(nodeId, since).catch((e: unknown) => this.client.log("warn", `saving node state: ${String(e)}`));
    }
    const left = since + this.connectGraceMs - now;
    if (left <= 0) {
      this.graceOver.add(nodeId);
      return true;
    }
    if (!this.graceTimers.has(nodeId) && !this.closed) {
      const t = setTimeout(() => {
        this.graceTimers.delete(nodeId);
        this.graceOver.add(nodeId);
        this.reportStates(nodeId); // still not connected: unavailable now
      }, left);
      t.unref?.();
      this.graceTimers.set(nodeId, t);
    }
    return false;
  }

  private send(id: string, avail: "available" | "unavailable" | "unknown", reported: object | undefined, reason = ""): void {
    this.client.stateWithReason(id, avail, reason, reported).catch((e: unknown) => this.client.log("warn", `reporting state ${id}: ${String(e)}`));
  }

  // --- commands --------------------------------------------------------------

  async command(extCapId: string, name: string, args: Record<string, unknown>): Promise<void> {
    const ref = parseCapId(extCapId);
    const n = ref && this.nodes.get(ref.nodeId);
    const b = n?.bindings.find((x) => x.capId === extCapId);
    const ctrl = this.ctrl;
    if (!ref || !n || !b) throw new PluginError("unknown_capability", `unknown capability ${extCapId}`);
    if (!ctrl || !ctrl.isConnected(ref.nodeId)) throw ErrUnavailable;
    const clusters = ctrl.snapshot(ref.nodeId)?.endpoints.find((e) => e.number === ref.endpoint)?.clusters ?? {};
    const plan = planCommand(b, name, args, clusters);
    if (plan.memo) n.memo.set(b.capId, { ...n.memo.get(b.capId), ...plan.memo });
    try {
      await ctrl.execute(ref.nodeId, ref.endpoint, plan.ops);
    } catch (e) {
      throw new PluginError("device_error", e instanceof Error ? e.message : String(e));
    }
  }
}

/**
 * Whether the endpoint belongs to a bridged device its bridge reports as
 * unreachable (BridgedDeviceBasicInformation.reachable false), on the
 * endpoint itself or on a bridged-device endpoint listing it as a part.
 */
export function unreachable(snap: NodeSnapshot, endpoint: number): boolean {
  for (const ep of snap.endpoints) {
    const bdbi = ep.clusters.bridgedDeviceBasicInformation;
    if (!bdbi || bdbi.reachable !== false) continue;
    if (ep.number === endpoint) return true;
    const parts = ep.clusters.descriptor?.partsList;
    if (Array.isArray(parts) && parts.some((p) => Number(p) === endpoint)) return true;
  }
  return false;
}
