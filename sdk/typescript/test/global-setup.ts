import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

let dir = "";

// Builds cmd/sdk-testcore once; the tests start it as the fake core.
export default function setup(): () => void {
  dir = mkdtempSync(join(tmpdir(), "sdk-testcore-"));
  const bin = join(dir, "sdk-testcore");
  execFileSync("go", ["build", "-o", bin, "./cmd/sdk-testcore"], {
    cwd: resolve(import.meta.dirname, "../../.."),
    env: { ...process.env, CGO_ENABLED: "0" },
    stdio: "inherit",
  });
  process.env.SDK_TESTCORE_BIN = bin;
  return () => rmSync(dir, { recursive: true, force: true });
}
