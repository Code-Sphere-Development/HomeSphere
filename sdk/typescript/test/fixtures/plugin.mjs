// A minimal plugin run as a child process by test/process.test.ts.
import { run } from "../../dist/index.js";

run("fixture", {
  async start() {},
  async command() {},
  async action() {},
  async configChanged() {},
});
