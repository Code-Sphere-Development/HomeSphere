// Management actions of the Matter plugin (all min: admin in plugin.yaml).
//
// The core waits 10 s for an action. Commissioning can take longer, so
// commission starts a background job and answers with its result if it is
// done within commissionWaitMs, else with {state: "running"}; the page then
// polls commission_status (same pattern as the Zigbee plugin's network map).
import "./storage.js"; // before any matter.js import: configures its environment
import { PluginError } from "@smarthome/plugin-sdk";
import { ManualPairingCodeCodec, QrPairingCodeCodec } from "@matter/main/types";
import { UnknownNodeError, type Controller, type FabricInfo, type PairingPayload } from "./controller.js";
import { redactSecrets } from "./mapping.js";

/** How long commission waits for the job before answering "running". */
export const commissionWaitMs = 8000;

/**
 * Validates a pairing code: an 11 or 21 digit manual code (spaces and dashes,
 * including typographic ones from copied text, allowed) or a QR payload "MT:…". Throws PluginError invalid_code.
 */
export function parsePairingCode(input: unknown): PairingPayload {
  if (typeof input !== "string" || input.trim() === "") throw new PluginError("invalid_code", "no pairing code given");
  const raw = input.trim();
  if (raw.toUpperCase().startsWith("MT:")) {
    let data;
    try {
      data = QrPairingCodeCodec.decode("MT:" + raw.slice(3))[0];
    } catch (e) {
      throw new PluginError("invalid_code", `invalid QR code: ${e instanceof Error ? e.message : String(e)}`);
    }
    if (!data) throw new PluginError("invalid_code", "invalid QR code");
    const out: PairingPayload = { passcode: data.passcode, discriminator: data.discriminator };
    if (data.vendorId) out.vendorId = data.vendorId;
    if (data.productId) out.productId = data.productId;
    return out;
  }
  const digits = raw.replace(/[\s\-\u2010-\u2015\u2212]/g, "");
  if (!/^\d+$/.test(digits) || (digits.length !== 11 && digits.length !== 21)) {
    throw new PluginError("invalid_code", "a pairing code has 11 or 21 digits or starts with MT:");
  }
  try {
    ManualPairingCodeCodec.decode(digits);
  } catch (e) {
    throw new PluginError("invalid_code", `invalid pairing code: ${e instanceof Error ? e.message : String(e)}`);
  }
  return { pairingCode: digits };
}

function nodeIdArg(payload: unknown): string {
  const v = (payload as Record<string, unknown> | undefined)?.node_id;
  const s = typeof v === "number" && Number.isSafeInteger(v) ? String(v) : typeof v === "string" ? v.trim() : "";
  if (!/^\d+$/.test(s)) throw new PluginError("invalid_args", "node_id must be a node ID");
  return s;
}

export interface NodeView {
  node_id: string;
  name: string;
  vendor: string;
  product: string;
  serial: string;
  reachable: boolean;
  fabrics: FabricInfo[];
}

/** What the actions need besides the controller (bridge.ts). */
export interface NodeNames {
  nodeInfo(nodeId: string): { name: string; serial: string } | undefined;
  syncNode(nodeId: string): void;
}

type JobState = "idle" | "running" | "done" | "failed";

interface CommissionJob {
  state: JobState;
  node_id?: string;
  name?: string;
  error?: string;
  error_code?: string;
}

/** Sorts by name (case-insensitive), then numerically by node ID. */
export function sortNodes<T extends { name: string; node_id: string }>(list: T[]): T[] {
  return [...list].sort((a, b) => {
    const na = a.name.toLowerCase();
    const nb = b.name.toLowerCase();
    if (na !== nb) return na < nb ? -1 : 1;
    const ia = BigInt(a.node_id);
    const ib = BigInt(b.node_id);
    return ia < ib ? -1 : ia > ib ? 1 : 0;
  });
}

export class Actions {
  private job: CommissionJob = { state: "idle" };
  private running: Promise<void> | undefined;

  constructor(
    private readonly controller: () => Controller | undefined,
    private readonly names: NodeNames,
    private readonly signal: AbortSignal,
    private readonly waitMs = commissionWaitMs,
  ) {}

  private ctrl(): Controller {
    const c = this.controller();
    if (!c) throw new PluginError("unavailable", "the Matter controller is not running");
    return c;
  }

  async handle(action: string, payload: unknown): Promise<unknown> {
    try {
      switch (action) {
        case "commission":
          return await this.commission(payload);
        case "commission_status":
          return this.jobView();
        case "decommission":
          return await this.decommission(nodeIdArg(payload));
        case "open_commissioning_window":
          return await this.openWindow(nodeIdArg(payload));
        case "list_nodes":
          return await this.listNodes((payload as Record<string, unknown> | undefined)?.live === true);
        case "interview":
          return await this.interview(nodeIdArg(payload));
        case "takeover_candidates":
          return this.serials();
        case "node_details":
          return this.details(nodeIdArg(payload));
      }
    } catch (e) {
      if (e instanceof UnknownNodeError) throw new PluginError("unknown_node", e.message);
      throw e;
    }
    throw new PluginError("unknown_action", `unknown action ${action}`);
  }

  private jobView(): CommissionJob {
    return { ...this.job };
  }

  private async commission(payload: unknown): Promise<CommissionJob> {
    const parsed = parsePairingCode((payload as Record<string, unknown> | undefined)?.code);
    const ctrl = this.ctrl();
    if (this.job.state === "running") throw new PluginError("busy", "a device is being commissioned already");
    this.job = { state: "running" };
    const job = (async () => {
      try {
        const nodeId = await ctrl.commission(parsed, this.signal);
        this.names.syncNode(nodeId);
        const name = this.names.nodeInfo(nodeId)?.name ?? ctrl.snapshot(nodeId)?.basic.productName;
        this.job = { state: "done", node_id: nodeId, name: typeof name === "string" && name !== "" ? name : `Matter ${nodeId}` };
      } catch (e) {
        if (this.signal.aborted) return;
        const msg = e instanceof Error ? e.message : String(e);
        const code = /passcode/i.test(msg) ? "wrong_code" : /no device|not found|timed? ?out|discover/i.test(msg) ? "not_found" : "commission_failed";
        this.job = { state: "failed", error: msg, error_code: code };
      }
    })();
    this.running = job;
    let timer: NodeJS.Timeout | undefined;
    await Promise.race([job, new Promise<void>((r) => (timer = setTimeout(r, this.waitMs)))]);
    clearTimeout(timer);
    return this.jobView();
  }

  /** Resolves when the current commission job ended (tests). */
  async settled(): Promise<void> {
    await this.running;
  }

  private async decommission(nodeId: string): Promise<{ ok: true }> {
    const ctrl = this.ctrl();
    if (!ctrl.nodeIds().includes(nodeId)) throw new UnknownNodeError(nodeId);
    if (!ctrl.isConnected(nodeId)) throw new PluginError("unreachable", "the device is not reachable; our fabric cannot be removed from it now");
    try {
      await ctrl.decommission(nodeId);
    } catch (e) {
      throw new PluginError("decommission_failed", e instanceof Error ? e.message : String(e));
    }
    return { ok: true };
  }

  private async openWindow(nodeId: string): Promise<{ manual_code: string; qr_code: string; expires_at: string }> {
    const ctrl = this.ctrl();
    if (!ctrl.nodeIds().includes(nodeId)) throw new UnknownNodeError(nodeId);
    if (!ctrl.isConnected(nodeId)) throw new PluginError("unreachable", "the device is not reachable");
    const w = await ctrl.openCommissioningWindow(nodeId);
    return { manual_code: w.manualCode, qr_code: w.qrCode, expires_at: w.expiresAt.toISOString() };
  }

  private async view(ctrl: Controller, nodeId: string, live = true): Promise<NodeView> {
    const snap = ctrl.snapshot(nodeId);
    const b = snap?.basic ?? {};
    const s = (v: unknown) => (typeof v === "string" ? v.trim() : "");
    const fabrics = await ctrl.fabrics(nodeId, live).catch(() => []);
    return {
      node_id: nodeId,
      name: this.names.nodeInfo(nodeId)?.name ?? (s(b.nodeLabel) || s(b.productName) || `Matter ${nodeId}`),
      vendor: s(b.vendorName),
      product: s(b.productName),
      serial: s(b.serialNumber),
      reachable: ctrl.isConnected(nodeId),
      fabrics: [...fabrics].sort((x, y) => x.label.localeCompare(y.label) || x.vendor_id - y.vendor_id),
    };
  }

  /**
   * The nodes; without live the fabric column comes from the cache, so the
   * list answers at once and the page asks again with live for all fabrics.
   */
  private async listNodes(live: boolean): Promise<NodeView[]> {
    const ctrl = this.ctrl();
    return sortNodes(await Promise.all(ctrl.nodeIds().map((id) => this.view(ctrl, id, live))));
  }

  private async interview(nodeId: string): Promise<NodeView> {
    const ctrl = this.ctrl();
    if (!ctrl.nodeIds().includes(nodeId)) throw new UnknownNodeError(nodeId);
    if (!ctrl.isConnected(nodeId)) throw new PluginError("unreachable", "the device is not reachable");
    await ctrl.interview(nodeId);
    this.names.syncNode(nodeId);
    return this.view(ctrl, nodeId);
  }

  /**
   * Everything the controller knows about a node, as plain JSON (big
   * numbers as strings): for diagnosis and for mapping new devices.
   */
  private details(nodeId: string): unknown {
    const snap = this.ctrl().snapshot(nodeId);
    if (!snap) throw new UnknownNodeError(nodeId);
    const endpoints = [...snap.endpoints]
      .sort((a, b) => a.number - b.number)
      .map((e) => ({ number: e.number, device_types: e.deviceTypes, clusters: redactSecrets(e.clusters) }));
    return JSON.parse(JSON.stringify({ node_id: snap.nodeId, basic: snap.basic, endpoints }, (_k, v) => (typeof v === "bigint" ? v.toString() : v)));
  }

  /** Serial numbers of our nodes; the page matches them against the HA bridge's devices. */
  private serials(): { serials: string[] } {
    const ctrl = this.ctrl();
    const out = new Set<string>();
    for (const id of ctrl.nodeIds()) {
      const s = ctrl.snapshot(id)?.basic.serialNumber;
      if (typeof s === "string" && s.trim() !== "") out.add(s.trim());
    }
    return { serials: [...out].sort() };
  }
}
