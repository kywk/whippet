import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  return {
    plugins: [react()],
    build: {
      // 語言包維持獨立檔案，只下載選用的語言。
      assetsInlineLimit: (file) => file.includes('/locales/') ? false : undefined,
      rollupOptions: {
        // React changes far less often than the app; keep it cached across releases.
        output: { manualChunks: (id) => /node_modules\/(react|react-dom|scheduler)\//.test(id) ? 'react' : undefined },
      },
    },
    server: {
      port: 5173,
      strictPort: true,
      proxy: {
        '/api': {
          target: env.WHIPPET_API_PROXY_TARGET || 'http://localhost:8080',
          changeOrigin: false,
          ws: true,
        },
        '^/mcp$': {
          target: env.WHIPPET_API_PROXY_TARGET || 'http://localhost:8080',
          changeOrigin: false,
        },
      },
    },
  };
});
