import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["test/**/*.test.ts"],
    testTimeout: 15000,
    hookTimeout: 120000,
    // go build of the test core runs once, in globalSetup.
    globalSetup: ["test/global-setup.ts"],
  },
});
