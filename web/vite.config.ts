import { sveltekit } from '@sveltejs/kit/vite';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [sveltekit(), svelteTesting()],
  server: {
    // Dev: the core serves the API; the dev server forwards it (same origin for the browser).
    proxy: { '/api': { target: 'http://localhost:8080', ws: true, changeOrigin: false } }
  },
  // Component tests opt into a DOM with `// @vitest-environment happy-dom`.
  test: { include: ['src/**/*.test.ts'], environment: 'node' }
});
