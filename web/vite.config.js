import { readFileSync } from 'node:fs';
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const license = readFileSync(new URL('../LICENSE', import.meta.url));
const backend = process.env.BACKEND || 'http://localhost:8080';

export default defineConfig({
  plugins: [
    svelte(),
    {
      name: 'hearth-license',
      generateBundle() {
        this.emitFile({type: 'asset', fileName: 'LICENSE-Hearth.txt', source: license});
      },
      configureServer(server) {
        server.middlewares.use('/LICENSE-Hearth.txt', (_, res) => {
          res.setHeader('Content-Type', 'text/plain; charset=utf-8');
          res.end(license);
        });
      },
    },
  ],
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
