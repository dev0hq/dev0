import { defineConfig } from 'vitepress';

const GITHUB_REPO = 'https://github.com/dev0hq/dev0';
const GITHUB_BLOB = `${GITHUB_REPO}/blob/main`;

export default defineConfig({
  title: 'dev0',
  description:
    'Lightweight, Docker-free local and remote dev workbench. Native Go + Wails desktop app & dev0d daemon with native pure-Go proxy, PHP, MySQL, PostgreSQL, Redis, Mailpit, .test sites, SSH/SFTP, Remote Devboxes, SQL, HTTP/webhooks, plugins, and PR/MR reviews.',
  lang: 'en-US',
  base: '/dev0/',
  appearance: 'dark',
  cleanUrls: true,
  lastUpdated: true,
  srcExclude: ['README.md', 'package.json', 'package-lock.json', 'node_modules/**'],

  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/dev0/icon.svg' }],
    ['meta', { name: 'theme-color', content: '#151412' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'dev0' }],
    ['meta', { property: 'og:title', content: 'dev0 — Local dev workbench for Windows' }],
    [
      'meta',
      {
        property: 'og:description',
        content:
          'Docker-free native Windows workbench for Nginx, PHP, MySQL, PostgreSQL, Redis, Mailpit, .test TLS sites, SSH/SFTP, SQL databases, HTTP/webhooks, and PR/MR reviews.',
      },
    ],
    ['meta', { property: 'og:url', content: 'https://dev0hq.github.io/dev0/' }],
    ['meta', { property: 'og:image', content: 'https://dev0hq.github.io/dev0/social-preview.png' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ['meta', { name: 'twitter:title', content: 'dev0 — Local dev workbench for Windows' }],
    [
      'meta',
      {
        name: 'twitter:description',
        content: 'Config-driven, Docker-free local dev stack manager for Windows built with Go and Wails v3.',
      },
    ],
    ['meta', { name: 'twitter:image', content: 'https://dev0hq.github.io/dev0/social-preview.png' }],
  ],

  markdown: {
    config(md) {
      // Rewrite relative links escaping docs/ (e.g. ../internal/config/config.go) to GitHub
      // so canonical docs stay browsable both in GitHub and on GitHub Pages with zero dead links.
      const defaultLinkOpen =
        md.renderer.rules.link_open ??
        ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options));

      md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
        const href = tokens[idx].attrGet('href');
        if (href && href.startsWith('../') && !href.startsWith('../assets/')) {
          const target = href.replace(/^(?:\.\.\/)+/, '');
          tokens[idx].attrSet('href', `${GITHUB_BLOB}/${target}`);
          tokens[idx].attrSet('target', '_blank');
          tokens[idx].attrSet('rel', 'noreferrer');
        }
        return defaultLinkOpen(tokens, idx, options, env, self);
      };

      // Preserve Go template placeholders ({{.ConfigFile}}) inside inline code without Vue interpolation.
      const defaultCodeInline =
        md.renderer.rules.code_inline ??
        ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options));

      md.renderer.rules.code_inline = (tokens, idx, options, env, self) => {
        if (tokens[idx].content.includes('{{')) {
          tokens[idx].attrSet('v-pre', '');
        }
        return defaultCodeInline(tokens, idx, options, env, self);
      };

      // Render architecture Mermaid blocks as the Warm Graphite SVG component on the docs site,
      // while leaving the original Mermaid fence untouched in docs/architecture.md for GitHub.
      const defaultFence =
        md.renderer.rules.fence ??
        ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options));

      md.renderer.rules.fence = (tokens, idx, options, env, self) => {
        const token = tokens[idx];
        if (token.info.trim() === 'mermaid' && token.content.includes('ModuleHost')) {
          return '<ArchitectureDiagram />';
        }
        return defaultFence(tokens, idx, options, env, self);
      };
    },
  },

  themeConfig: {
    logo: '/icon.svg',
    siteTitle: 'dev0',

    nav: [
      { text: 'Guide', link: '/guide/getting-started', activeMatch: '/(guide|migration)/' },
      { text: 'Reference', link: '/configuration', activeMatch: '/(configuration|reference)/' },
      { text: 'Architecture', link: '/architecture', activeMatch: '/(architecture|ui-kit|contributing)/' },
      { text: 'Releases', link: `${GITHUB_REPO}/releases` },
    ],

    sidebar: [
      {
        text: 'Guide',
        items: [
          { text: 'Getting Started', link: '/guide/getting-started' },
          { text: 'Declarative Workspaces', link: '/guide/workspaces' },
          { text: 'Headless Daemon (dev0d)', link: '/guide/daemon' },
          { text: 'Remote SSH Devboxes', link: '/guide/remotes' },
          { text: 'Native Go Proxy & FastCGI', link: '/guide/native-proxy' },
          { text: 'Database Workbench', link: '/guide/database' },
          { text: 'Packs & Plugins', link: '/guide/plugins' },
          { text: 'Plugin Authoring Guide', link: '/guide/plugin-authoring' },
          { text: 'Migrating from Laragon or XAMPP', link: '/guide/migration' },
          { text: 'Modules Overview', link: '/guide/modules' },
          { text: 'Custom Services (services.d)', link: '/guide/custom-services' },
          { text: 'Security & Guardrails', link: '/guide/security' },
          { text: 'Local MCP Bridge', link: '/guide/mcp' },
        ],
      },
      {
        text: 'Migration',
        items: [
          { text: 'Upgrading v11 → v12', link: '/migration/v11-to-v12' },
          { text: 'Upgrading v10 → v11', link: '/migration/v10-to-v11' },
          { text: 'Upgrading v9 → v10', link: '/migration/v9-to-v10' },
          { text: 'Upgrading v8 → v9', link: '/migration/v8-to-v9' },
          { text: 'Upgrading v7 → v8', link: '/migration/v7-to-v8' },
          { text: 'Upgrading v6 → v7', link: '/migration/v6-to-v7' },
          { text: 'Upgrading v4/v5 → v6', link: '/migration/v5-to-v6' },
          { text: 'Upgrading v4 → v5', link: '/migration/v4-to-v5' },
          { text: 'Upgrading v3 → v4', link: '/migration/v3-to-v4' },
          { text: 'Upgrading v2 → v3', link: '/migration/v2-to-v3' },
          { text: 'Upgrading v1 → v2', link: '/migration/v1-to-v2' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'Configuration', link: '/configuration' },
          { text: 'CLI & Helper Flags', link: '/reference/cli' },
          { text: 'Footprint & Benchmarks', link: '/reference/benchmarks' },
          { text: 'Troubleshooting & FAQ', link: '/reference/troubleshooting' },
        ],
      },
      {
        text: 'Architecture & Contributing',
        items: [
          { text: 'Architecture Overview', link: '/architecture' },
          { text: 'UI Kit', link: '/ui-kit' },
          { text: 'Development & Contributing', link: '/contributing/development' },
        ],
      },
    ],

    socialLinks: [{ icon: 'github', link: GITHUB_REPO }],

    search: {
      provider: 'local',
      options: {
        miniSearch: {
          options: {
            tokenize: (str) => str.toLowerCase().split(/[\s\-_./:]+/).filter(Boolean),
          },
        },
      },
    },

    outline: {
      level: [2, 3],
      label: 'On this page',
    },

    editLink: {
      pattern: `${GITHUB_REPO}/edit/main/docs/:path`,
      text: 'Edit this page on GitHub',
    },

    lastUpdated: {
      text: 'Last updated',
    },

    footer: {
      message: 'MIT Licensed · Zero telemetry · Windows 10/11',
      copyright: '© 2026 Bikash Shrestha',
    },
  },
});
