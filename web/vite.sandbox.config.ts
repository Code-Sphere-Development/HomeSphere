import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';

/**
 * The runtime script of the sandbox frame (src/lib/sandbox/runtime.ts,
 * spec 10.4): a second build after the app's, into build/_sandbox/runtime.js,
 * which the core embeds and serves under each frame token. One self-contained
 * ES module: no SvelteKit, no chunks, nothing it would have to fetch (the
 * frame's CSP allows no connections).
 */
export default defineConfig({
  publicDir: false,
  build: {
    outDir: 'build/_sandbox',
    // The app's build is already in build/.
    emptyOutDir: false,
    copyPublicDir: false,
    target: 'es2022',
    minify: true,
    sourcemap: false,
    modulePreload: false,
    lib: {
      entry: fileURLToPath(new URL('./src/lib/sandbox/runtime.ts', import.meta.url)),
      formats: ['es'],
      fileName: () => 'runtime.js'
    },
    // A single file: the module's import() of the widget stays native.
    rolldownOptions: {
      output: { codeSplitting: false }
    }
  }
});
