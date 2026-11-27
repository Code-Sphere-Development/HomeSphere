// The Matter controller: a matter.js ServerNode with ControllerBehavior whose
// commissioned peers are ClientNodes (matter.js 0.18 controller API, see
// docs/MIGRATION_CONTROLLER_018.md of matter.js). The node itself is never
// commissionable; it opens only the operational UDP port (ephemeral) and
// mDNS. Peers are subscribed automatically and re-subscribed after a loss;
// matter.js keeps the highest event number per peer and asks for events
// from there on, so presses during a gap are delivered after reconnecting.
//
// This module translates between matter.js and plain data (NodeSnapshot,
// MatterEvent) so the rest of the plugin does not depend on matter.js types.
import "./storage.js"; // configures the matter.js environment first
import { ChangeNotificationService, ClientNode, ControllerBehavior, Logger, LogLevel, NodeConnectionState, Seconds, ServerNode } from "@matter/main";
import { FabricAuthority, Read } from "@matter/main/protocol";
import type { EndpointSnapshot, NodeSnapshot, Operation } from "./mapping.js";
import type { MatterEvent } from "./events.js";
import { logSafe } from "./logtext.js";

/** Cluster behaviors whose state goes into a snapshot (everything mapping.ts reads). */
const snapshotClusters = [
  "descriptor",
  "onOff",
  "levelControl",
  "colorControl",
  "doorLock",
  "windowCovering",
  "thermostat",
  "fanControl",
  "temperatureMeasurement",
  "relativeHumidityMeasurement",
  "illuminanceMeasurement",
  "pressureMeasurement",
  "flowMeasurement",
  "airQuality",
  "smokeCoAlarm",
  "wifiNetworkDiagnostics",
  "threadNetworkDiagnostics",
  "occupancySensing",
  "booleanState",
  "powerSource",
  "electricalPowerMeasurement",
  "electricalEnergyMeasurement",
  "switch",
  "bridgedDeviceBasicInformation", // reachable of bridged devices
];
const snapshotSet = new Set(snapshotClusters);
const structureClusters = new Set(["basicInformation", "descriptor"]);

/** Decoded pairing payload: a manual code as given or the values of a QR code. */
export type PairingPayload =
  | { pairingCode: string }
  | { passcode: number; discriminator?: number; vendorId?: number; productId?: number };

export interface FabricInfo {
  label: string;
  vendor_id: number;
}

export interface CommissioningWindow {
  manualCode: string;
  qrCode: string;
  expiresAt: Date;
}

/** Callbacks of the controller; all run synchronously from matter.js events. */
export interface ControllerListener {
  /** A node's structure or BasicInformation changed (or it was added): re-map it. */
  structureChanged(nodeId: string): void;
  /** Attributes of an endpoint changed: report the states of its capabilities. */
  attributesChanged(nodeId: string, endpoint: number): void;
  /** A Switch or DoorLock cluster event occurred. */
  clusterEvent(nodeId: string, endpoint: number, event: MatterEvent): void;
  /** The node's subscription came up (true) or was lost (false). */
  connectionChanged(nodeId: string, connected: boolean): void;
  /** The node is gone (decommissioned, deleted). */
  nodeRemoved(nodeId: string): void;
}

/** What the plugin needs from a controller; MatterController implements it, tests fake it. */
export interface Controller {
  nodeIds(): string[];
  snapshot(nodeId: string): NodeSnapshot | undefined;
  isConnected(nodeId: string): boolean;
  commission(payload: PairingPayload, signal?: AbortSignal): Promise<string>;
  decommission(nodeId: string): Promise<void>;
  openCommissioningWindow(nodeId: string): Promise<CommissioningWindow>;
  /** live: ask the node (all fabrics, can take seconds); else the cached list (our own fabric). */
  fabrics(nodeId: string, live?: boolean): Promise<FabricInfo[]>;
  interview(nodeId: string): Promise<void>;
  execute(nodeId: string, endpoint: number, ops: Operation[]): Promise<void>;
  close(): Promise<void>;
}

/** Thrown for unknown nodes; the plugin maps it to the error code unknown_node. */
export class UnknownNodeError extends Error {
  constructor(nodeId: string) {
    super(`unknown node ${nodeId}`);
    this.name = "UnknownNodeError";
  }
}

const windowSeconds = 900;
const fabricsReadTimeoutMs = 4000;

/** Plain copy of matter.js state: objects and arrays are copied, bigint and binary data kept as they are. */
function plain(v: unknown, depth = 0): unknown {
  if (v === null || typeof v !== "object" || depth > 8) return v;
  if (ArrayBuffer.isView(v)) return v;
  if (Array.isArray(v)) return v.map((x) => plain(x, depth + 1));
  const out: Record<string, unknown> = {};
  for (const k of Object.keys(v)) out[k] = plain((v as Record<string, unknown>)[k], depth + 1);
  return out;
}

function timeout<T>(p: Promise<T>, ms: number, what: string): Promise<T> {
  let t: NodeJS.Timeout | undefined;
  return Promise.race([
    p.finally(() => clearTimeout(t)),
    new Promise<T>((_, rej) => {
      t = setTimeout(() => rej(new Error(`${what} timed out`)), ms);
    }),
  ]);
}

export class MatterController implements Controller {
  private readonly watched = new Map<ClientNode, () => void>();
  /** Node IDs of peers once known: a peer being deleted can no longer be asked. */
  private readonly ids = new WeakMap<ClientNode, string>();
  /** Peers whose fabric label was checked this run. */
  private readonly labelSynced = new WeakSet<ClientNode>();

  private constructor(
    private readonly node: ServerNode,
    private readonly listener: ControllerListener,
    private readonly label: string,
    private readonly log: (level: "warn", msg: string) => void,
  ) {}

  /**
   * Creates the controller node and reuses or creates the controller fabric,
   * with the listener installed but not online yet: the caller attaches what
   * the listener needs and then calls goOnline(), which connects and
   * subscribes every commissioned peer. So nothing of the first reports
   * (including events that happened while the plugin was down) is missed.
   */
  static async create(
    label: string,
    listener: ControllerListener,
    log: (level: "warn", msg: string) => void = () => {},
  ): Promise<MatterController> {
    Logger.level = LogLevel.WARN;
    const node = await ServerNode.create(ServerNode.RootEndpointWithoutGroupcast.with(ControllerBehavior), {
      id: "controller",
      commissioning: { enabled: false }, // never commissionable itself
      controller: { adminFabricLabel: label },
      subscriptions: { persistenceEnabled: false },
      basicInformation: {
        vendorName: "HomeSphere",
        productName: "Matter controller",
        nodeLabel: label,
        hardwareVersion: 1,
        softwareVersion: 1,
      },
    } as never);
    try {
      const authority = await node.env.load(FabricAuthority);
      await authority.defaultFabric({ adminFabricLabel: label } as never);
      const c = new MatterController(node, listener, label, log);
      c.install();
      // Peers from the storage load asynchronously; until they are, their
      // node IDs are unknown (the bridge would treat them as new nodes).
      const loads = await Promise.allSettled([...node.peers].map((p) => p.construction.ready));
      for (const r of loads) {
        // Such a peer is unusable this run (its node is not reported); say so.
        if (r.status === "rejected") log("warn", `loading a commissioned node from storage failed: ${logSafe(r.reason instanceof Error ? r.reason.message : String(r.reason))}`);
      }
      return c;
    } catch (e) {
      await node.close().catch(() => {});
      throw e;
    }
  }

  /** Goes online: connects and subscribes the commissioned peers. */
  async goOnline(): Promise<void> {
    await this.node.start();
  }

  // Listeners go in before start(): going online connects the peers.
  private install(): void {
    const changes = this.node.env.get(ChangeNotificationService);
    changes.change.on((change: any) => {
      const peer = change.endpoint?.ownerOfType?.(ClientNode.RootEndpoint);
      if (!(peer instanceof ClientNode)) return; // the controller itself
      const nodeId = this.nodeIdOf(peer);
      if (nodeId === undefined) return; // not (yet) commissioned
      const id: string | undefined = change.behavior?.id;
      const ep: number = change.endpoint.number;
      switch (change.kind) {
        case "update":
          if (id !== undefined && structureClusters.has(id)) this.listener.structureChanged(nodeId);
          if (id !== undefined && snapshotSet.has(id)) this.listener.attributesChanged(nodeId, ep);
          break;
        case "event":
          if (id === "switch" || id === "doorLock") {
            this.listener.clusterEvent(nodeId, ep, {
              cluster: id,
              name: String(change.event?.propertyName ?? change.event?.name ?? ""),
              payload: (plain(change.payload) as Record<string, unknown>) ?? {},
              number: change.number,
            });
          }
          break;
        case "readable":
          this.listener.attributesChanged(nodeId, ep);
          break;
      }
    });
    for (const peer of this.node.peers) this.watch(peer);
    this.node.peers.added.on((peer: ClientNode) => this.watch(peer));
    this.node.peers.deleted.on((peer: ClientNode) => {
      const nodeId = this.nodeIdOf(peer);
      this.watched.get(peer)?.();
      this.watched.delete(peer);
      if (nodeId !== undefined) this.listener.nodeRemoved(nodeId);
    });
  }

  private watch(peer: ClientNode): void {
    if (this.watched.has(peer)) return;
    const onConn = (state: NodeConnectionState) => {
      const nodeId = this.nodeIdOf(peer);
      if (nodeId !== undefined) this.listener.connectionChanged(nodeId, state === NodeConnectionState.Connected);
      if (state === NodeConnectionState.Connected) void this.syncFabricLabel(peer);
    };
    const onSeeded = () => {
      const nodeId = this.nodeIdOf(peer);
      if (nodeId !== undefined) this.listener.structureChanged(nodeId);
    };
    const onChanged = (kind: unknown) => {
      const nodeId = this.nodeIdOf(peer);
      if (nodeId !== undefined && (kind === "partsReady" || kind === "serversChanged")) this.listener.structureChanged(nodeId);
    };
    peer.lifecycle.connectionStateChanged.on(onConn);
    peer.lifecycle.seeded.on(onSeeded);
    peer.lifecycle.changed.on(onChanged as never);
    this.watched.set(peer, () => {
      peer.lifecycle.connectionStateChanged.off(onConn);
      peer.lifecycle.seeded.off(onSeeded);
      peer.lifecycle.changed.off(onChanged as never);
    });
  }

  /**
   * Renames our fabric on the peer when its label differs from ours (fabrics
   * commissioned under an older label keep it until told otherwise).
   */
  private async syncFabricLabel(peer: ClientNode): Promise<void> {
    if (this.labelSynced.has(peer)) return; // once per run: a flapping peer must not loop
    this.labelSynced.add(peer);
    try {
      const ours = ((peer.state as any).operationalCredentials?.fabrics ?? []) as any[];
      if (ours.length === 0 || ours.every((f) => String(f.label ?? "") === this.label)) return;
      await (peer as any).commandsOf("operationalCredentials").updateFabricLabel({ label: this.label });
    } catch (e) {
      this.log("warn", `renaming the fabric on node ${this.ids.get(peer) ?? "?"} failed: ${logSafe(e instanceof Error ? e.message : String(e))}`);
    }
  }

  private nodeIdOf(peer: ClientNode): string | undefined {
    const known = this.ids.get(peer);
    if (known !== undefined) return known;
    // Touching the state of a peer that is still loading from storage makes
    // its initialization asynchronous, which matter.js refuses for known
    // peers ("Unsupported async initialization"): the peer is then lost.
    if (peer.construction.status !== "active") return undefined;
    let addr: { nodeId: unknown } | undefined;
    try {
      addr = (peer.state as any).commissioning?.peerAddress;
    } catch {
      return undefined; // closed or not initialized
    }
    if (addr === undefined) return undefined;
    const id = String(addr.nodeId);
    this.ids.set(peer, id);
    return id;
  }

  private peer(nodeId: string): ClientNode {
    for (const p of this.node.peers.commissioned) if (this.nodeIdOf(p) === nodeId) return p;
    throw new UnknownNodeError(nodeId);
  }

  nodeIds(): string[] {
    return this.node.peers.commissioned.map((p) => this.nodeIdOf(p)).filter((id): id is string => id !== undefined);
  }

  isConnected(nodeId: string): boolean {
    try {
      return this.peer(nodeId).lifecycle.isConnected;
    } catch {
      return false;
    }
  }

  snapshot(nodeId: string): NodeSnapshot | undefined {
    let peer: ClientNode;
    try {
      peer = this.peer(nodeId);
    } catch {
      return undefined;
    }
    if (!peer.lifecycle.isSeeded) return undefined;
    const basic = (plain((peer.state as any).basicInformation) as Record<string, unknown>) ?? {};
    const endpoints: EndpointSnapshot[] = [];
    for (const ep of peer.endpoints as Iterable<any>) {
      const supported = Object.keys(ep.behaviors.supported ?? {});
      const clusters: EndpointSnapshot["clusters"] = {};
      for (const id of supported) if (snapshotSet.has(id)) clusters[id] = plain(ep.state[id]) as Record<string, unknown>;
      const list = (ep.state.descriptor?.deviceTypeList ?? []) as { deviceType: number }[];
      endpoints.push({ number: Number(ep.number), deviceTypes: list.map((d) => Number(d.deviceType)), clusters });
    }
    return { nodeId, basic, endpoints };
  }

  async commission(payload: PairingPayload, signal?: AbortSignal): Promise<string> {
    const peer = await this.node.peers.commission({ ...payload, abort: signal } as never);
    const nodeId = this.nodeIdOf(peer);
    if (nodeId === undefined) throw new Error("commissioned node has no address");
    this.watch(peer);
    return nodeId;
  }

  async decommission(nodeId: string): Promise<void> {
    // Removes our fabric from the device (it stays in other fabrics) and
    // then the node locally; fails if the device cannot be reached.
    await this.peer(nodeId).decommission();
  }

  async openCommissioningWindow(nodeId: string): Promise<CommissioningWindow> {
    const w = await this.peer(nodeId).openEnhancedCommissioningWindow(Seconds(windowSeconds));
    return { manualCode: w.manualPairingCode, qrCode: w.qrPairingCode, expiresAt: new Date(Date.now() + windowSeconds * 1000) };
  }

  /**
   * All fabrics of the node (label and vendor), read without fabric filter;
   * falls back to the cached list (our own fabric) if the read fails.
   */
  async fabrics(nodeId: string, live = true): Promise<FabricInfo[]> {
    const peer = this.peer(nodeId);
    const fromCache = () =>
      (((peer.state as any).operationalCredentials?.fabrics ?? []) as any[]).map((f) => ({ label: String(f.label ?? ""), vendor_id: Number(f.vendorId ?? 0) }));
    if (!live || !peer.lifecycle.isConnected) return fromCache();
    const read = async () => {
      const out: FabricInfo[] = [];
      const req = { ...Read({ attributes: [{ endpointId: 0, clusterId: 0x3e, attributeId: 1 }], fabricFilter: false } as never), includeKnownVersions: true };
      for await (const chunk of (peer.interaction as any).read(req)) {
        for await (const report of chunk as AsyncIterable<any>) {
          if (report.kind === "attr-value" && Array.isArray(report.value)) {
            for (const f of report.value) out.push({ label: String(f.label ?? ""), vendor_id: Number(f.vendorId ?? f.vendorID ?? 0) });
          }
        }
      }
      return out;
    };
    try {
      return await timeout(read(), fabricsReadTimeoutMs, "reading fabrics");
    } catch {
      return fromCache();
    }
  }

  async interview(nodeId: string): Promise<void> {
    // A fresh subscription re-reads every attribute (documented way to force one).
    const peer = this.peer(nodeId);
    await peer.set({ network: { autoSubscribe: false } } as never);
    await peer.set({ network: { autoSubscribe: true } } as never);
  }

  async execute(nodeId: string, endpoint: number, ops: Operation[]): Promise<void> {
    const peer = this.peer(nodeId);
    const ep: any = endpoint === 0 ? peer : (peer.endpoints as any).for(endpoint);
    if (!ep) throw new UnknownNodeError(`${nodeId}/${endpoint}`);
    for (const op of ops) {
      if (op.op === "invoke") {
        const cmd = ep.commandsOf(op.cluster)?.[op.command];
        if (typeof cmd !== "function") throw new Error(`${op.cluster}.${op.command} not available`);
        await cmd.call(ep.commandsOf(op.cluster), op.request);
      } else {
        await ep.setStateOf(op.cluster, op.values);
      }
    }
  }

  async close(): Promise<void> {
    await this.node.close();
  }
}
