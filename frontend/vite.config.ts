import { defineConfig, type Plugin } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const PRELOAD_FONT_PATTERNS = [
  /(?:^|\/)ibm-plex-sans-latin[^/]*\.woff2$/,
  /(?:^|\/)bricolage-grotesque-latin[^/]*\.woff2$/,
  /(?:^|\/)jetbrains-mono-latin[^/]*\.woff2$/,
];

function preloadFontsPlugin(): Plugin {
  let resolvedBase = '/';
  return {
    name: 'dev0-preload-fonts',
    configResolved(config) {
      resolvedBase = config.base;
    },
    transformIndexHtml: {
      order: 'post',
      handler(_html, ctx) {
        if (!ctx.bundle) return [];
        const hrefs: string[] = [];
        for (const fileName of Object.keys(ctx.bundle)) {
          if (PRELOAD_FONT_PATTERNS.some((re) => re.test(fileName))) {
            hrefs.push(resolvedBase + fileName.replace(/^\/+/, ''));
          }
        }
        hrefs.sort();
        return hrefs.map((href) => ({
          tag: 'link',
          attrs: {
            rel: 'preload',
            as: 'font',
            type: 'font/woff2',
            crossorigin: true,
            href,
          },
          injectTo: 'head' as const,
        }));
      },
    },
  };
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [svelte(), preloadFontsPlugin()],
  build: {
    target: 'es2022',
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return;
          if (id.includes('/bits-ui/') || id.includes('\\bits-ui\\')) return 'vendor-bits-ui';
          if (id.includes('/@floating-ui/') || id.includes('\\@floating-ui\\')) return 'vendor-bits-ui';
          if (id.includes('/floating-ui-core/') || id.includes('\\floating-ui-core\\')) return 'vendor-bits-ui';
          if (id.includes('/runed/') || id.includes('\\runed\\')) return 'vendor-bits-ui';
        },
      },
    },
  },
});
