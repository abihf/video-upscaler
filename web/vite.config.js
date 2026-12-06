import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

export default defineConfig({
  plugins: [svelte(), {
    name: 'dashboard-root',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (new URL(req.url, 'http://localhost').pathname !== '/') return next();
        res.writeHead(302, { Location: '/dashboard/queue' }).end();
      });
    },
  }],
  server: {
    host: '127.0.0.1',
    proxy: { '/dashboard/api/': { target: 'http://127.0.0.1:8080', changeOrigin: false } },
  },
});
