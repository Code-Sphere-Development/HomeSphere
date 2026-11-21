import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { createInterface } from "node:readline";
import { tmpdir } from "node:os";
import { join } from "node:path";

/** A message as protojson (camelCase keys), e.g. {hello: {pluginId: "x"}}. */
export type Json = Record<string, any>;

/** The Go fake core (cmd/sdk-testcore) serving one session on a temp socket. */
export class TestCore {
  readonly socket: string;
  private readonly dir: string;
  private readonly proc: ChildProcessWithoutNullStreams;
  private readonly queue: Json[] = [];
  private waiter: ((m: Json) => void) | undefined;
  private listening: Promise<void>;

  constructor() {
    let base = tmpdir();
    if (base.length > 60) base = "/tmp"; // Unix socket paths are short
    this.dir = mkdtempSync(join(base, "sdkts"));
    this.socket = join(this.dir, "p.sock");
    this.proc = spawn(process.env.SDK_TESTCORE_BIN!, ["-socket", this.socket]);
    this.proc.stderr.pipe(process.stderr);
    this.listening = new Promise((resolve) => {
      createInterface({ input: this.proc.stdout }).on("line", (line) => {
        const m = JSON.parse(line) as Json;
        if (m.listening) return resolve();
        if (this.waiter) {
          const w = this.waiter;
          this.waiter = undefined;
          w(m);
        } else {
          this.queue.push(m);
        }
      });
    });
  }

  ready(): Promise<void> {
    return this.listening;
  }

  /** Next message from the plugin; fails after 5 s. */
  next(): Promise<Json> {
    const m = this.queue.shift();
    if (m) return Promise.resolve(m);
    return new Promise((resolve, reject) => {
      const t = setTimeout(() => reject(new Error("no message from plugin")), 5000);
      this.waiter = (msg) => {
        clearTimeout(t);
        resolve(msg);
      };
    });
  }

  /** Sends a CoreMessage (protojson) to the plugin. */
  send(m: Json): void {
    this.proc.stdin.write(JSON.stringify(m) + "\n");
  }

  stop(): void {
    this.proc.kill();
    rmSync(this.dir, { recursive: true, force: true });
  }
}
