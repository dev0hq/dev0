import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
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

function ustarHeader(relPath: string, size: number): Buffer {
  let name = relPath;
  let prefix = '';
  if (Buffer.byteLength(relPath, 'utf8') > 100) {
    const slash = relPath.lastIndexOf('/');
    if (slash <= 0) {
      throw new Error(`embedBundlePlugin: path exceeds 100 bytes: ${relPath}`);
    }
    prefix = relPath.slice(0, slash);
    name = relPath.slice(slash + 1);
    if (Buffer.byteLength(name, 'utf8') > 100 || Buffer.byteLength(prefix, 'utf8') > 155) {
      throw new Error(`embedBundlePlugin: path exceeds USTAR limits: ${relPath}`);
    }
  }
  const hdr = Buffer.alloc(512, 0);
  hdr.write(name, 0, 100, 'utf8');
  hdr.write('0000644\0', 100, 8, 'ascii');
  hdr.write('0000000\0', 108, 8, 'ascii');
  hdr.write('0000000\0', 116, 8, 'ascii');
  hdr.write(size.toString(8).padStart(11, '0') + '\0', 124, 12, 'ascii');
  hdr.write('00000000000\0', 136, 12, 'ascii');
  hdr.write('        ', 148, 8, 'ascii');
  hdr.write('0', 156, 1, 'ascii');
  hdr.write('ustar\0', 257, 6, 'ascii');
  hdr.write('00', 263, 2, 'ascii');
  if (prefix) {
    hdr.write(prefix, 345, 155, 'utf8');
  }
  let sum = 0;
  for (let i = 0; i < 512; i++) sum += hdr[i];
  hdr.write(sum.toString(8).padStart(6, '0') + '\0 ', 148, 8, 'ascii');
  return hdr;
}

function collectDistFiles(rootDir: string, curDir = rootDir, out: string[] = []): string[] {
  for (const entry of fs.readdirSync(curDir, { withFileTypes: true })) {
    const full = path.join(curDir, entry.name);
    if (entry.isDirectory()) {
      collectDistFiles(rootDir, full, out);
    } else if (entry.isFile()) {
      const rel = path.relative(rootDir, full).replace(/\\/g, '/');
      if (rel === 'embed.tar.gz') continue;
      out.push(rel);
    }
  }
  return out;
}

function embedBundlePlugin(): Plugin {
  let outDir = 'dist';
  return {
    name: 'dev0-embed-bundle',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      if (!fs.existsSync(outDir)) return;
      const files = collectDistFiles(outDir).sort();
      const chunks: Buffer[] = [];
      for (const rel of files) {
        const data = fs.readFileSync(path.join(outDir, rel));
        chunks.push(ustarHeader(rel, data.length));
        chunks.push(data);
        const rem = data.length % 512;
        if (rem !== 0) {
          chunks.push(Buffer.alloc(512 - rem, 0));
        }
      }
      chunks.push(Buffer.alloc(1024, 0));
      const gz = zlib.gzipSync(Buffer.concat(chunks), { level: 9 });
      fs.writeFileSync(path.join(outDir, 'embed.tar.gz'), gz);
    },
  };
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [svelte(), preloadFontsPlugin(), embedBundlePlugin()],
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
