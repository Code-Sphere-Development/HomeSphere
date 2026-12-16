import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { svelteTesting } from '@testing-library/svelte/vite';
import { fileURLToPath } from 'node:url';
import { defineConfig, type Plugin } from 'vitest/config';
import { writeMapStyles } from './scripts/map-style.mjs';

/**
 * The styles of the vector map are built here (the style builder is a
 * development tool, not part of the app) into static/map/ (git-ignored):
 * SvelteKit serves them in development and copies them into the build.
 * The config hook runs before SvelteKit reads the static directory.
 */
function mapStyles(): Plugin {
  return {
    name: 'hs-map-styles',
    config() {
      writeMapStyles(fileURLToPath(new URL('./static/map', import.meta.url)));
    }
  };
}

export default defineConfig({
  plugins: [
    mapStyles(),
    // SvelteKit 3: the configuration lives here (no svelte.config.js).
    sveltekit({
      preprocess: vitePreprocess(),
      // Kit 3 renamed $lib to #lib; the app keeps $lib.
      alias: { $lib: 'src/lib' },
      adapter: adapter({ pages: 'build', assets: 'build', fallback: 'index.html', precompress: false, strict: false })
    }),
    svelteTesting()
  ],
  server: {
    // Dev: the core serves the API; the dev server forwards it (same origin for the browser).
    proxy: { '/api': { target: 'http://localhost:8080', ws: true, changeOrigin: false } }
  },
  // Component tests opt into a DOM with `// @vitest-environment happy-dom`.
  test: { include: ['src/**/*.test.ts'], environment: 'node' }
});
