// Bundles the plugin into one self-contained ES module,
// plugins/matter/dist/main.js (matter.js and the SDK included), so the
// plugin tree needs no node_modules. Run by `npm run build` after tsc.
import { build } from "esbuild";

// matter.js's SQLite storage drivers import bun:sqlite and node:sqlite
// statically (node:sqlite does not exist before Node 22.5). The plugin uses
// the file storage driver, so both are replaced by stubs that fail if used.
const sqliteStub = {
  name: "sqlite-stub",
  setup(b) {
    b.onResolve({ filter: /^(bun|node):sqlite$/ }, (args) => ({ path: args.path, namespace: "sqlite-stub" }));
    b.onLoad({ filter: /.*/, namespace: "sqlite-stub" }, () => ({
      contents:
        "const unavailable = () => { throw new Error('SQLite storage is not available in the Matter plugin'); };\n" +
        "export const Database = unavailable, DatabaseSync = unavailable, constants = {};\n",
      loader: "js",
    }));
  },
};

await build({
  entryPoints: ["src/main.ts"],
  outfile: "../../plugins/matter/dist/main.js",
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node20",
  legalComments: "eof",
  logLevel: "warning",
  plugins: [sqliteStub],
  // CommonJS dependencies (grpc-js) call require() for Node built-ins.
  banner: { js: "import { createRequire as __smarthomeRequire } from 'node:module'; const require = __smarthomeRequire(import.meta.url);" },
});
