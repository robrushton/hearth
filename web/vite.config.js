import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const backend = process.env.BACKEND || 'http://localhost:8080';

export default defineConfig({
  plugins: [svelte()],
  build: {
    // LiveKit is one ~600 kB chunk of its own, loaded when voice is first used.
    chunkSizeWarningLimit: 700,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': backend,
      '/uploads': backend,
      '/ws': { target: backend.replace(/^http/, 'ws'), ws: true },
    },
  },
});
