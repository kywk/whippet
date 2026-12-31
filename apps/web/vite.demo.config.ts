import { resolve } from 'node:path';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: './',
  plugins: [
    react(),
    {
      name: 'whippet-demo-index-html',
      enforce: 'post',
      generateBundle(_options, bundle) {
        const entry = bundle['demo.html'];
        if (entry) {
          entry.fileName = 'index.html';
        }
      },
    },
  ],
  build: {
    outDir: 'dist/demo',
    emptyOutDir: true,
    // 語言包維持獨立檔案，只下載選用的語言。
    assetsInlineLimit: (file) => file.includes('/locales/') ? false : undefined,
    rollupOptions: {
      input: resolve(__dirname, 'demo.html'),
      output: {
        manualChunks: (id) => (/node_modules\/(react|react-dom|scheduler)\//.test(id) ? 'react' : undefined),
      },
    },
  },
});
