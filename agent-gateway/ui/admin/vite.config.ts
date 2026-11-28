import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

const proxy = {
  '/v1': {
    target: process.env.GATEWAY_API_PROXY_TARGET || 'http://127.0.0.1:8080',
    changeOrigin: false,
  },
};

export default defineConfig({
  plugins: [react()],
  base: './',
  server: { port: 5174, strictPort: true, proxy },
  preview: { port: 4174, strictPort: true, proxy },
});
