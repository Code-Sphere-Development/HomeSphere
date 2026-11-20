import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [sveltekit()],
  server: {
    // Dev: the core serves the API; the dev server forwards it (same origin for the browser).
    proxy: { '/api': { target: 'http://localhost:8080', ws: true, changeOrigin: false } }
  },
  test: { include: ['src/**/*.test.ts'], environment: 'node' }
});
