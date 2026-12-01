// Matter plugin: a matter.js controller behind the plugin channel. No server
// of its own: besides the plugin socket to the core it opens only what Matter
// needs (the operational UDP port and mDNS).
import { dataDir, StateStore } from "./storage.js"; // first: configures matter.js
import { run, type Client, type Context, type Handler } from "@smarthome/plugin-sdk";
import { Actions } from "./actions.js";
import { Bridge } from "./bridge.js";
import { MatterController } from "./controller.js";

/** The admin fabric label other apps show for our fabric. */
const fabricLabel = "HomeSphere";

class MatterPlugin implements Handler {
  private bridge: Bridge | undefined;
  private controller: MatterController | undefined;
  private actions: Actions | undefined;

  async start(ctx: Context, client: Client): Promise<void> {
    if (dataDir === "") throw new Error("SMARTHOME_PLUGIN_DATA is not set");
    const store = StateStore.forDataDir(dataDir);
    await store.load();
    const bridge = new Bridge(client, store, undefined, client.locale === "en" ? "en" : "de");
    this.bridge = bridge;
    this.actions = new Actions(() => this.controller, bridge, ctx.signal);
    const controller = await MatterController.create(fabricLabel, bridge, (level, msg) => client.log(level, msg));
    this.controller = controller;
    bridge.attach(controller); // before going online: the first reports must find the bridge ready
    try {
      await controller.goOnline();
    } catch (e) {
      bridge.close();
      await controller.close().catch(() => {});
      throw e;
    }
    ctx.signal.addEventListener("abort", () => {
      bridge.close();
      // Best effort: the SDK exits the process right after Shutdown.
      controller.close().catch(() => {});
    });
    client.log("info", `Matter controller running with ${controller.nodeIds().length} node(s)`);
  }

  async command(_ctx: Context, extCapId: string, name: string, args: Record<string, unknown>): Promise<void> {
    if (!this.bridge) throw new Error("not started");
    await this.bridge.command(extCapId, name, args);
  }

  async action(_ctx: Context, action: string, payload: unknown): Promise<unknown> {
    if (!this.actions) throw new Error("not started");
    return this.actions.handle(action, payload);
  }

  async configChanged(): Promise<void> {
    // The plugin has no settings.
  }
}

run("matter", new MatterPlugin());
