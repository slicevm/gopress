import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: '/wp-admin/',
  plugins: [react()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    proxy: {
      '/wp-json': 'http://localhost:8080',
      '/wp-login.php': 'http://localhost:8080',
      '/wp-content': 'http://localhost:8080',
      '/_gopress': 'http://localhost:8080',
    },
  },
});
