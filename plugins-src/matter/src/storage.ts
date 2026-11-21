// Storage of the Matter plugin, all inside the plugin data directory
// (SMARTHOME_PLUGIN_DATA): matter.js keeps the fabric and the peers under
// <dataDir>/matter, the plugin its own small state in <dataDir>/state.json.
//
// Importing this module configures matter.js's Node.js environment, so it
// must be imported before anything from @matter/main (the environment is
// created when @matter/nodejs is loaded). matter.js must not read process
// arguments, environment variables or a config file of its own, and must not
// trap signals: the plugin SDK owns SIGTERM/SIGINT and the process exit.
import { config } from "@matter/nodejs/config";
import { mkdir, readFile, rename, writeFile } from "node:fs/promises";
import { join } from "node:path";

/** The plugin data directory, or "" when the core did not set one. */
export const dataDir = process.env.SMARTHOME_PLUGIN_DATA ?? "";

/** Where matter.js keeps its storage. */
export const matterStoragePath = dataDir === "" ? "" : join(dataDir, "matter");

if (matterStoragePath !== "") config.defaultStoragePath = matterStoragePath;
config.loadProcessArgv = false;
config.loadProcessEnv = false;
config.loadConfigFile = false;
config.trapProcessSignals = false;
config.trapUnhandledErrors = false;
config.setProcessExitCodeOnError = false;

/** What the plugin remembers across restarts. */
export interface PluginState {
  /** Highest Matter event number reported per event capability (decimal strings). */
  lastEvents: Record<string, string>;
  /**
   * Per node: since when (ms since the epoch) it has been waiting for its
   * first connection, kept across restarts so restarting the plugin does not
   * start the connect grace again (bridge.ts).
   */
  awaiting: Record<string, number>;
}

/** The plugin's own state file; writes are serialized and atomic (temp file + rename). */
export class StateStore {
  private state: PluginState = { lastEvents: {}, awaiting: {} };
  private writing: Promise<void> = Promise.resolve();

  constructor(private readonly file: string) {}

  static forDataDir(dir: string): StateStore {
    return new StateStore(join(dir, "state.json"));
  }

  /** Loads the file; a missing or unreadable file starts empty (it only holds event numbers). */
  async load(): Promise<void> {
    try {
      const raw = JSON.parse(await readFile(this.file, "utf8")) as Partial<PluginState>;
      const ev = raw.lastEvents && typeof raw.lastEvents === "object" ? raw.lastEvents : {};
      const aw = raw.awaiting && typeof raw.awaiting === "object" ? raw.awaiting : {};
      this.state = {
        lastEvents: Object.fromEntries(Object.entries(ev).filter(([, v]) => typeof v === "string" && /^\d+$/.test(v))),
        awaiting: Object.fromEntries(Object.entries(aw).filter(([, v]) => typeof v === "number" && Number.isFinite(v) && v > 0)),
      };
    } catch {
      this.state = { lastEvents: {}, awaiting: {} };
    }
  }

  awaitingSince(nodeId: string): number | undefined {
    return this.state.awaiting[nodeId];
  }

  /** Records (or with undefined clears) since when a node waits for its first connection. */
  setAwaitingSince(nodeId: string, since: number | undefined): Promise<void> {
    if (since === undefined) {
      if (!(nodeId in this.state.awaiting)) return this.writing;
      delete this.state.awaiting[nodeId];
    } else {
      this.state.awaiting[nodeId] = since;
    }
    return this.save();
  }

  lastEvent(capId: string): bigint {
    const v = this.state.lastEvents[capId];
    return v === undefined ? -1n : BigInt(v);
  }

  setLastEvent(capId: string, n: bigint): Promise<void> {
    this.state.lastEvents[capId] = n.toString();
    return this.save();
  }

  /** Forgets everything about a node (decommissioned). */
  forgetNode(nodeId: string): Promise<void> {
    for (const k of Object.keys(this.state.lastEvents)) if (k.startsWith(`${nodeId}/`)) delete this.state.lastEvents[k];
    delete this.state.awaiting[nodeId];
    return this.save();
  }

  private save(): Promise<void> {
    const body = JSON.stringify(this.state);
    this.writing = this.writing
      .catch(() => {})
      .then(async () => {
        const dir = join(this.file, "..");
        await mkdir(dir, { recursive: true, mode: 0o700 });
        const tmp = `${this.file}.tmp`;
        await writeFile(tmp, body, { mode: 0o600 });
        await rename(tmp, this.file);
      });
    return this.writing;
  }
}
