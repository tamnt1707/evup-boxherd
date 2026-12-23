import { defineConfig } from 'astro/config';

export default defineConfig({
  outDir: '../internal/web/static',
  // The server's Content-Security-Policy allows no inline scripts or styles.
  build: { inlineStylesheets: 'never' },
  vite: {
    build: { assetsInlineLimit: 0 },
    server: { fs: { allow: ['..'] } },
  },
});
