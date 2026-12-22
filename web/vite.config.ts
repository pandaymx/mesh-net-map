import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5198,
    proxy: {
      '/api': 'http://127.0.0.1:4310',
    },
  },
  build: {
    outDir: '../cmd/mesh-net-map/dist',
    emptyOutDir: true,
  },
});
