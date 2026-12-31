<script setup lang="ts">
import { ref } from 'vue';
import { withBase } from 'vitepress';
import servicesDark from '../../../assets/services-dark.png';
import sitesDark from '../../../assets/sites-dark.png';
import databaseDark from '../../../assets/database-dark.png';
import httpDark from '../../../assets/http-dark.png';
import servicesLight from '../../../assets/services-light.png';

type ShotId = 'services' | 'sites' | 'database' | 'http' | 'light';

interface Shot {
  id: ShotId;
  label: string;
  route: string;
  src: string;
  alt: string;
  caption: string;
  width: number;
  height: number;
}

const shots: Shot[] = [
  {
    id: 'services',
    label: 'Services',
    route: 'dev0://services',
    src: servicesDark,
    alt: 'dev0 Services view in dark theme showing managed local daemons with sample data',
    caption: 'Start, stop, restart, and health-probe Nginx, PHP, MySQL, PostgreSQL, Redis, Mailpit, and custom services.d manifests.',
    width: 1240,
    height: 760,
  },
  {
    id: 'sites',
    label: 'Sites',
    route: 'dev0://sites',
    src: sitesDark,
    alt: 'dev0 Sites view showing discovered .test projects, Git badges, TLS, and .env controls',
    caption: 'Auto-discovers .test projects with Git branch/dirty badges, PHP switching, .env editing, watchers, and local TLS.',
    width: 1240,
    height: 760,
  },
  {
    id: 'database',
    label: 'Databases',
    route: 'dev0://database',
    src: databaseDark,
    alt: 'dev0 Databases view showing MySQL, PostgreSQL, and SQLite explorer with Safe Mode enabled',
    caption: 'MySQL, PostgreSQL, and SQLite explorer (including over SSH) with backups, schema diff, and read-only Safe Mode guards.',
    width: 1240,
    height: 760,
  },
  {
    id: 'http',
    label: 'HTTP',
    route: 'dev0://http',
    src: httpDark,
    alt: 'dev0 HTTP and Webhooks view showing local API client and webhook catcher',
    caption: 'Send local API requests, capture incoming webhooks, inspect payloads, and replay them against .test targets.',
    width: 1240,
    height: 760,
  },
  {
    id: 'light',
    label: 'Light',
    route: 'dev0://services?theme=light',
    src: servicesLight,
    alt: 'dev0 Services view in light theme with Warm Stone surface tokens',
    caption: 'Same Warm Graphite token set tuned for Warm Stone light mode and compact or comfortable density.',
    width: 1240,
    height: 760,
  },
];

const activeShotId = ref<ShotId>('services');

const moduleRows = [
  {
    name: 'Services & Topology',
    summary:
      'Lifecycle, health probes, port-conflict ownership, and layered SVG Stack Topology for Nginx, PHP-CGI/FPM, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, native Go proxy, and services.d/*.json daemons.',
  },
  {
    name: 'Sites & Workspaces',
    summary:
      'Zero-config .test discovery, ephemeral branch worktree stacks (<branch>.<site>.test + cloned non-prod DB), .dev0.json v10 templates & per-workspace activeOverlay, .dev0.bundle team bundles, .dev0.vault secrets, TLS certs, and tunnels.',
  },
  {
    name: 'Databases (HeidiSQL Workbench)',
    summary:
      'MySQL/MariaDB, PostgreSQL, MSSQL, and SQLite 8-tab workbench with folder grouping, inline SSH tunnels, FK autocomplete, visual multi-engine EXPLAIN & Plan Drift (--cli db plan-check), streaming Parquet/NDJSON analytics, pure-Go CDC, repo SQL (.dev0/queries), streaming Data Diff v2, SAVEPOINT tx controls, zero-plaintext DEV0ENC2 backups, and Ctrl+P Quick Jump.',
  },
  {
    name: 'Redis Studio v3',
    summary:
      'Folder-grouped SCAN browser, consumer-group ops (XGROUP/XCLAIM/XAUTOCLAIM), filtered prefix memory scan, single-shard cluster MONITOR, redacted keyspace snapshot diff, and Safe Mode.',
  },
  {
    name: 'SSH & Remotes',
    summary:
      'Multi-tab SSH sessions, bastion hosts, TOFU known_hosts, SFTP editor, daemon-owned local port forwards, and canonical Devbox v5 remote control (systemd/supervisord/docker-compose/pm2).',
  },
  {
    name: 'HTTP Studio v4',
    summary:
      'OpenAPI 3, Postman v2.1, Insomnia v4 & HAR 1.2 import/export, keyring-backed Cookie Jar, multipart uploads, GraphQL WS subscriptions, pure-Go gRPC v2 (.proto + live streams), Collection Runner history, and webhook catcher.',
  },
  {
    name: 'Logs, Trace & Multi-Window Sync',
    summary:
      'Unified live log stream (Ctrl+` drawer) with adaptive backoff, regex alerts & redacted export, Timeline v2 (OTLP/Chrome-Trace), persistent dev0d PTY tabs (cap 32), and WindowSyncHub v3 lease-locked state sync.',
  },
  {
    name: 'Reviews, mcpcore Hub & Plugins v9',
    summary:
      '6-forge PR/MR inbox with CI check annotations & draft reviews, unified Wails-free mcpcore Hub (23/23 tools, 6/6 resources, 5/5 prompts, Streamable HTTP 2025-06-18, Last-Event-ID, /mcp/events retired), Plugin Protocol v9 streaming (session tokens, PR_SET_NO_NEW_PRIVS, mandatory Ed25519/Cosign or TOFU registries, macOS sandbox), Doctor diagnostics, and zero-binary SMTP fallback.',
  },
];

type ConfigTab = 'project' | 'service' | 'global';

const configSnippets: Record<
  ConfigTab,
  { label: string; path: string; note: string; code: string }
> = {
  project: {
    label: '.dev0.json',
    path: '<project>/.dev0.json',
    note: 'Commit alongside your app to define runtimes, domain, watchers, environment overlays, and extra log files.',
    code: `{
  "schemaVersion": 10,
  "name": "My App",
  "domain": "myapp.test",
  "runtime": "php",
  "docRoot": "public",
  "services": ["php", "mysql", "redis"],
  "queriesDir": ".dev0/queries",
  "worktree": { "domainSuffix": "test", "cloneDb": true },
  "watchers": [
    { "name": "vite", "command": "npm run dev", "autoStart": true }
  ],
  "overlays": {
    "local": { "env": "local", "dbConnId": "local-mysql", "safeMode": false },
    "staging": { "env": "staging", "sshTunnels": ["staging-eu"], "safeMode": true }
  },
  "logFiles": ["storage/logs/laravel.log"]
}`,
  },
  service: {
    label: 'services.d/*.json',
    path: '%AppData%\\dev0\\services.d\\caddy.json',
    note: 'Add any daemon or override a built-in ID (nginx, php, mysql, postgres, redis, mailpit) with a single JSON manifest.',
    code: `{
  "id": "caddy",
  "name": "Caddy",
  "category": "web",
  "binaryNames": ["caddy.exe"],
  "defaultPorts": [2019, 8080],
  "argsTemplate": ["run", "--config", "{{.ConfigFile}}"],
  "logPaths": ["{{.LogsDir}}/caddy.log"],
  "healthProbe": "http:http://127.0.0.1:2019/config/",
  "enabled": true
}`,
  },
  global: {
    label: 'config.json',
    path: '%AppData%\\dev0\\config.json',
    note: 'Generated automatically on first launch with schemaVersion 10, native proxy, dev0d IPC v10, ownDataPlane/ownMCP enabled, windowSync, and Safe Mode enabled.',
    code: `{
  "schemaVersion": 10,
  "ui": { "theme": "system", "density": "comfortable", "fontSize": 14 },
  "network": { "wwwRoots": ["%UserProfile%\\\\www"], "tld": "test", "bindAddress": "127.0.0.1" },
  "safety": { "safeModeDefault": true },
  "daemon": { "enabled": true, "autoStart": true, "idleTimeoutSec": 300, "ownProxy": false, "ownTunnels": false, "ownScheduler": false, "ownPTY": false, "ownMCP": true, "ownDataPlane": true },
  "proxy": { "engine": "native", "httpPort": 80, "httpsPort": 443 },
  "windowSync": { "enabled": true, "syncActiveWorkspace": true },
  "worktrees": { "autoCloneDb": false, "autoCleanup": true, "maxActive": 10 }
}`,
  },
};

const activeConfigTab = ref<ConfigTab>('project');
const copied = ref(false);
let copyTimer: ReturnType<typeof setTimeout> | undefined;

async function copySnippet() {
  const code = configSnippets[activeConfigTab.value].code;
  try {
    await navigator.clipboard.writeText(code);
    copied.value = true;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copied.value = false;
    }, 1800);
  } catch {
    copied.value = false;
  }
}

const metrics = [
  { label: 'dev0.exe (v12.0.0)', value: '45.15 MiB', note: 'stripped · budget ≤ 48 MiB' },
  { label: 'dev0d.exe (v12.0.0)', value: '24.33 MiB', note: 'stripped · IPC v11 · budget ≤ 25 MiB' },
  { label: 'Eager index.js', value: '24.19 kB gz', note: '73.39 kB raw · 0 Svelte warnings · budget ≤ 80 kB / ≤ 26 kB gz' },
  { label: 'Fuzz targets & E2E', value: '84 / 30', note: '6×14 shard fuzz · 322 unit tests (52 files) · 129 E2E tests' },
  { label: 'Idle PrivWS (v1.x ref)', value: '109.5 MB', note: 'Incl. 6 WebView2 procs (vs 6.6 MB Laragon Win32)' },
];
</script>

<template>
  <div class="d0-home">
    <!-- Asymmetric split hero -->
    <section class="d0-hero">
      <div class="d0-container d0-hero-grid">
        <div class="d0-hero-copy">
          <div class="d0-eyebrow">
            <span class="d0-dot" aria-hidden="true"></span>
            <span>Windows 10/11 · Go 1.26 · Wails v3.1.0</span>
          </div>
          <h1 class="d0-h1">Local dev stack, without the Docker tax.</h1>
          <p class="d0-lede">
            Run native Nginx, PHP, MySQL/MariaDB, PostgreSQL, Redis, and Mailpit inside Windows Job
            Objects — paired with <code>.test</code> TLS sites, SSH/SFTP, SQL, HTTP/webhooks, and PR/MR
            reviews in one non-elevated desktop app.
          </p>
          <div class="d0-actions">
            <a class="d0-btn d0-btn-primary" :href="withBase('/guide/getting-started')">
              Get Started
            </a>
            <a class="d0-btn d0-btn-ghost" :href="withBase('/configuration')">
              Config Reference
            </a>
            <a
              class="d0-btn d0-btn-link"
              href="https://github.com/dev0hq/dev0"
              target="_blank"
              rel="noreferrer"
            >
              GitHub &rarr;
            </a>
          </div>
          <dl class="d0-hero-specs" aria-label="v12.0.0 engineering targets">
            <div>
              <dt>IPC / Schema</dt>
              <dd>v11 / v11</dd>
            </div>
            <div>
              <dt>Plugin Proto</dt>
              <dd>v10 stream</dd>
            </div>
            <div>
              <dt>Eager JS</dt>
              <dd>≤ 26 kB gz</dd>
            </div>
            <div>
              <dt>Fuzz targets</dt>
              <dd>84</dd>
            </div>
          </dl>
        </div>

        <div class="d0-hero-frame">
          <div class="d0-frame-bar">
            <div class="d0-frame-route">
              <span class="d0-dot d0-dot-sm" aria-hidden="true"></span>
              <span class="d0-frame-route-stack">
                <span
                  v-for="shot in shots"
                  :key="shot.id"
                  class="d0-route-item"
                  :class="{ 'is-active': shot.id === activeShotId }"
                  :aria-hidden="shot.id !== activeShotId"
                >
                  {{ shot.route }}
                </span>
              </span>
            </div>
            <div class="d0-frame-tabs" role="tablist" aria-label="dev0 interface preview">
              <button
                v-for="shot in shots"
                :key="shot.id"
                type="button"
                role="tab"
                class="d0-tab"
                :class="{ 'is-active': shot.id === activeShotId }"
                :aria-selected="shot.id === activeShotId"
                @click="activeShotId = shot.id"
              >
                {{ shot.label }}
              </button>
            </div>
          </div>
          <div class="d0-frame-body">
            <img
              v-for="shot in shots"
              :key="shot.id"
              :src="shot.src"
              :alt="shot.alt"
              :width="shot.width"
              :height="shot.height"
              :fetchpriority="shot.id === 'services' ? 'high' : 'auto'"
              :aria-hidden="shot.id !== activeShotId"
              class="d0-frame-img"
              :class="{ 'is-active': shot.id === activeShotId }"
              loading="eager"
              decoding="async"
            />
          </div>
          <div class="d0-frame-caption">
            <p
              v-for="shot in shots"
              :key="shot.id"
              class="d0-caption-item"
              :class="{ 'is-active': shot.id === activeShotId }"
              :aria-hidden="shot.id !== activeShotId"
            >
              {{ shot.caption }}
            </p>
            <span class="d0-frame-note">Captured from the real Svelte 5 UI with sample data.</span>
          </div>
        </div>
      </div>
    </section>

    <!-- Module specification rack -->
    <section class="d0-section">
      <div class="d0-container">
        <div class="d0-section-head">
          <span class="d0-section-kicker">01 · WORKBENCH MODULES</span>
          <h2 class="d0-h2">One desktop cockpit instead of six open windows.</h2>
          <p class="d0-section-sub">
            Every feature ships as an isolated backend module plus a lazy-loaded frontend module.
            Toggle any module from <code>enabledModules</code> in <code>config.json</code>.
          </p>
        </div>

        <div class="d0-rack-grid">
          <article v-for="mod in moduleRows" :key="mod.name" class="d0-rack-cell">
            <h3 class="d0-cell-title">{{ mod.name }}</h3>
            <p class="d0-cell-copy">{{ mod.summary }}</p>
          </article>
        </div>
        <div class="d0-section-foot d0-split-links">
          <a class="d0-inline-link" :href="withBase('/guide/modules')">
            Read the full modules walkthrough &rarr;
          </a>
          <a class="d0-inline-link" :href="withBase('/ui-kit')">
            Explore the UI Kit &rarr;
          </a>
        </div>
      </div>
    </section>

    <!-- Config-driven showcase -->
    <section class="d0-section d0-section-alt">
      <div class="d0-container d0-split">
        <div class="d0-split-copy">
          <span class="d0-section-kicker">02 · DECLARATIVE CONFIG</span>
          <h2 class="d0-h2">Three plain JSON surfaces. No hidden registry state.</h2>
          <p class="d0-section-sub">
            Add custom daemons like Caddy or Meilisearch by dropping a file into
            <code>services.d/</code>. Check <code>.dev0.json</code> into a repository so every
            teammate gets matching domains, PHP versions, and background watchers.
          </p>
          <ul class="d0-plain-list">
            <li>Secrets stay in Windows Credential Manager, never in JSON or SQLite.</li>
            <li><code>bindAddress</code> is locked strictly to loopback (<code>127.0.0.1</code> / <code>::1</code>).</li>
            <li>Protected env keys like <code>PATH</code> and <code>PHPRC</code> are blocked inside manifests.</li>
          </ul>
          <div class="d0-split-links">
            <a class="d0-inline-link" :href="withBase('/configuration')">
              Full schema reference &rarr;
            </a>
            <a class="d0-inline-link" :href="withBase('/guide/custom-services')">
              Add a custom service &rarr;
            </a>
          </div>
        </div>

        <div class="d0-code-panel">
          <div class="d0-code-head">
            <div class="d0-code-tabs" role="tablist" aria-label="Configuration examples">
              <button
                v-for="(item, key) in configSnippets"
                :key="key"
                type="button"
                role="tab"
                class="d0-tab"
                :class="{ 'is-active': activeConfigTab === key }"
                :aria-selected="activeConfigTab === key"
                @click="activeConfigTab = key as ConfigTab"
              >
                {{ item.label }}
              </button>
            </div>
            <button type="button" class="d0-copy-btn" @click="copySnippet">
              {{ copied ? 'Copied' : 'Copy' }}
            </button>
          </div>
          <div class="d0-code-path">{{ configSnippets[activeConfigTab].path }}</div>
          <pre class="d0-pre"><code>{{ configSnippets[activeConfigTab].code }}</code></pre>
          <p class="d0-code-note">{{ configSnippets[activeConfigTab].note }}</p>
        </div>
      </div>
    </section>

    <!-- Honest footprint ledger -->
    <section class="d0-section">
      <div class="d0-container">
        <div class="d0-section-head">
          <span class="d0-section-kicker">03 · MEASURED FOOTPRINT</span>
          <h2 class="d0-h2">Honest numbers from a real Windows 11 laptop.</h2>
          <p class="d0-section-sub">
            Measured on Windows 11 Pro (10.0.26300), Core i5-1235U, 31.7 GB RAM using Private
            Working Set (<code>WorkingSetPrivate</code>).
          </p>
        </div>

        <div class="d0-ledger">
          <div v-for="m in metrics" :key="m.label" class="d0-ledger-row">
            <span class="d0-ledger-label">{{ m.label }}</span>
            <span class="d0-ledger-value">{{ m.value }}</span>
            <span class="d0-ledger-note">{{ m.note }}</span>
          </div>
        </div>

        <p class="d0-takeaway">
          <strong>Honest takeaway:</strong> Laragon's native Win32 shell uses less idle RAM than
          dev0's WebView2 shell (<code>6.6 MB</code> vs <code>109.5 MB</code> PrivWS). Local
          databases like <code>mysqld.exe</code> dominate total stack memory, and dev0 trades
          ~100 MB of WebView2 RAM to replace separate DB, Redis, SSH, HTTP, and terminal tools
          without running a Docker/WSL 2 VM.
        </p>
        <a class="d0-inline-link" :href="withBase('/reference/benchmarks')">
          Reproduce these measurements in PowerShell &rarr;
        </a>
      </div>
    </section>

    <!-- Security & quick jump -->
    <section class="d0-section d0-section-alt d0-section-last">
      <div class="d0-container d0-cta-grid">
        <div>
          <span class="d0-section-kicker">04 · LEAST-PRIVILEGE BY DEFAULT</span>
          <h2 class="d0-h2">Never runs the GUI as Administrator.</h2>
          <p class="d0-section-sub">
            Only the one-shot <code>--sync-hosts</code> helper requests UAC elevation (CA trust
            runs per-user via <code>certutil -user</code>). Safe Mode blocks destructive SQL and
            Redis commands out of the box, CSP locks <code>connect-src 'self'</code>, and update
            checks default to off.
          </p>
        </div>
        <div class="d0-cta-links">
          <a class="d0-btn d0-btn-primary" :href="withBase('/guide/getting-started')">
            Install &amp; First 5 Minutes
          </a>
          <a class="d0-btn d0-btn-ghost" :href="withBase('/guide/migration')">
            Migrate from Laragon / XAMPP
          </a>
          <a class="d0-btn d0-btn-ghost" :href="withBase('/guide/security')">
            Security &amp; Network Policy
          </a>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.d0-home {
  color: var(--d0-text);
  font-family: var(--d0-font-ui);
  overflow-x: clip;
}

.d0-container {
  max-width: 1280px;
  margin: 0 auto;
  padding: 0 24px;
}

.d0-hero {
  padding: clamp(2.5rem, 6vw, 4.75rem) 0 clamp(2.5rem, 5vw, 4rem);
  border-bottom: 1px solid var(--d0-border);
}

.d0-hero-grid {
  display: grid;
  grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
  gap: clamp(2rem, 4vw, 3.5rem);
  align-items: center;
}

.d0-eyebrow {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-family: var(--d0-font-mono);
  font-size: 12px;
  font-weight: 500;
  color: var(--d0-muted);
  padding: 4px 10px;
  border: 1px solid var(--d0-border);
  border-radius: 5px;
  background: var(--d0-surface);
  margin-bottom: 18px;
}

.d0-dot {
  width: 8px;
  height: 8px;
  border-radius: 9999px;
  background: var(--d0-teal);
  flex-shrink: 0;
}

.d0-dot-sm {
  width: 7px;
  height: 7px;
}

.d0-h1 {
  font-family: var(--d0-font-display);
  font-size: clamp(2.15rem, 3.8vw, 3.05rem);
  font-weight: 700;
  line-height: 1.08;
  letter-spacing: -0.03em;
  color: var(--d0-text);
  margin: 0 0 18px;
  text-wrap: balance;
}

.d0-lede {
  font-size: 1.02rem;
  line-height: 1.6;
  color: var(--d0-text-2);
  max-width: 52ch;
  margin: 0 0 26px;
}

.d0-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 30px;
}

.d0-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 40px;
  padding: 0 16px;
  border-radius: 5px;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  border: 1px solid transparent;
  transition:
    background-color 140ms ease,
    border-color 140ms ease,
    color 140ms ease,
    transform 100ms ease;
}

.d0-btn:active {
  transform: translateY(1px);
}

.d0-btn-primary {
  background: var(--d0-accent);
  color: var(--d0-accent-ink);
}

.d0-btn-primary:hover {
  background: var(--d0-accent-hover);
  color: var(--d0-accent-ink);
}

.d0-btn-ghost {
  background: var(--d0-surface);
  color: var(--d0-text);
  border-color: var(--d0-border-strong);
}

.d0-btn-ghost:hover {
  background: var(--d0-surface-hover);
  border-color: var(--d0-accent-border);
}

.d0-btn-link {
  padding: 0 8px;
  color: var(--d0-text-2);
}

.d0-btn-link:hover {
  color: var(--d0-accent);
}

.d0-hero-specs {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
  padding-top: 18px;
  border-top: 1px solid var(--d0-border);
}

.d0-hero-specs dt {
  font-family: var(--d0-font-mono);
  font-size: 11px;
  color: var(--d0-muted);
  text-transform: uppercase;
  letter-spacing: 0.05em;
  margin-bottom: 4px;
}

.d0-hero-specs dd {
  font-family: var(--d0-font-mono);
  font-size: 15px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--d0-text);
  margin: 0;
}

/* Workbench preview frame */
.d0-hero-frame {
  border: 1px solid var(--d0-border-strong);
  border-radius: 8px;
  background: var(--d0-surface);
  box-shadow: var(--d0-shadow-lg);
  overflow: hidden;
}

.d0-frame-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  background: var(--d0-bg-deep);
  border-bottom: 1px solid var(--d0-border);
}

.d0-frame-route {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-family: var(--d0-font-mono);
  font-size: 12px;
  color: var(--d0-muted);
  white-space: nowrap;
}

.d0-frame-route-stack {
  display: inline-grid;
}

.d0-route-item {
  grid-area: 1 / 1;
  opacity: 0;
  pointer-events: none;
}

.d0-route-item.is-active {
  opacity: 1;
}

.d0-frame-tabs,
.d0-code-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.d0-tab {
  min-height: 28px;
  padding: 0 10px;
  border-radius: 4px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--d0-muted);
  font-family: var(--d0-font-mono);
  font-size: 12px;
  cursor: pointer;
  transition:
    color 120ms ease,
    background-color 120ms ease,
    border-color 120ms ease;
}

.d0-tab:hover {
  color: var(--d0-text);
  background: var(--d0-surface-hover);
}

.d0-tab.is-active {
  color: var(--d0-text);
  background: var(--d0-accent-bg);
  border-color: var(--d0-accent-border);
}

.d0-frame-body {
  display: grid;
  aspect-ratio: 1240 / 760;
  background: var(--d0-term-bg);
  overflow: hidden;
}

.d0-frame-img {
  grid-area: 1 / 1;
  display: block;
  width: 100%;
  height: 100%;
  object-fit: contain;
  object-position: top center;
  border: 0;
  border-radius: 0;
  opacity: 0;
  pointer-events: none;
  transition: opacity 150ms ease;
}

.d0-frame-img.is-active {
  opacity: 1;
  pointer-events: auto;
}

.d0-frame-caption {
  display: grid;
  gap: 4px;
  margin: 0;
  padding: 12px 14px;
  font-size: 13px;
  line-height: 1.5;
  color: var(--d0-text-2);
  border-top: 1px solid var(--d0-border);
  background: var(--d0-bg-ctx);
}

.d0-caption-item {
  grid-area: 1 / 1;
  margin: 0;
  opacity: 0;
  pointer-events: none;
}

.d0-caption-item.is-active {
  opacity: 1;
}

.d0-frame-note {
  display: block;
  font-family: var(--d0-font-mono);
  font-size: 11px;
  color: var(--d0-muted);
}

/* Sections */
.d0-section {
  padding: clamp(3rem, 6vw, 4.75rem) 0;
  border-bottom: 1px solid var(--d0-border);
}

.d0-section-alt {
  background: var(--d0-bg-ctx);
}

.d0-section-last {
  border-bottom: 0;
}

.d0-section-head {
  max-width: 68ch;
  margin-bottom: 28px;
}

.d0-section-kicker {
  display: inline-block;
  font-family: var(--d0-font-mono);
  font-size: 11.5px;
  font-weight: 500;
  letter-spacing: 0.08em;
  color: var(--d0-accent);
  margin-bottom: 10px;
}

.d0-h2 {
  font-family: var(--d0-font-display);
  font-size: clamp(1.55rem, 2.8vw, 2.15rem);
  font-weight: 700;
  line-height: 1.16;
  letter-spacing: -0.025em;
  margin: 0 0 12px;
  color: var(--d0-text);
}

.d0-section-sub {
  font-size: 0.98rem;
  line-height: 1.6;
  color: var(--d0-text-2);
  margin: 0;
}

.d0-section-sub code,
.d0-plain-list code,
.d0-takeaway code {
  font-family: var(--d0-font-mono);
  font-size: 0.88em;
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--d0-surface-2);
  border: 1px solid var(--d0-border);
}

/* Hairline rack matrix */
.d0-rack-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  border-top: 1px solid var(--d0-border);
  border-left: 1px solid var(--d0-border);
  background: var(--d0-surface);
}

.d0-rack-cell {
  padding: 20px 22px;
  border-right: 1px solid var(--d0-border);
  border-bottom: 1px solid var(--d0-border);
  transition: background-color 140ms ease;
}

.d0-rack-cell:hover {
  background: var(--d0-surface-hover);
}

.d0-cell-title {
  font-family: var(--d0-font-display);
  font-size: 1.12rem;
  font-weight: 700;
  margin: 0 0 6px;
  color: var(--d0-text);
}

.d0-cell-copy {
  margin: 0;
  font-size: 14px;
  line-height: 1.55;
  color: var(--d0-text-2);
}

.d0-section-foot {
  margin-top: 18px;
}

.d0-inline-link {
  display: inline-flex;
  align-items: center;
  font-size: 14px;
  font-weight: 600;
  color: var(--d0-accent);
  text-decoration: none;
}

.d0-inline-link:hover {
  text-decoration: underline;
  text-underline-offset: 4px;
}

/* Config split section */
.d0-split {
  display: grid;
  grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
  gap: clamp(1.75rem, 4vw, 3.5rem);
  align-items: start;
}

.d0-plain-list {
  margin: 18px 0 22px;
  padding-left: 18px;
  color: var(--d0-text-2);
  font-size: 14.5px;
  line-height: 1.65;
}

.d0-plain-list li + li {
  margin-top: 6px;
}

.d0-split-links {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
}

.d0-code-panel {
  border: 1px solid var(--d0-border-strong);
  border-radius: 8px;
  overflow: hidden;
  background: var(--d0-term-bg);
}

.d0-code-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  background: var(--d0-bg-deep);
  border-bottom: 1px solid var(--d0-border);
}

.d0-copy-btn {
  min-height: 28px;
  padding: 0 10px;
  border-radius: 4px;
  border: 1px solid var(--d0-border-strong);
  background: var(--d0-surface);
  color: var(--d0-text-2);
  font-family: var(--d0-font-mono);
  font-size: 11.5px;
  cursor: pointer;
}

.d0-copy-btn:hover {
  color: var(--d0-text);
  border-color: var(--d0-accent-border);
}

.d0-code-path {
  padding: 8px 14px 0;
  font-family: var(--d0-font-mono);
  font-size: 11.5px;
  color: var(--d0-muted);
}

.d0-pre {
  margin: 0;
  padding: 12px 14px 14px;
  overflow-x: auto;
  font-family: var(--d0-font-mono);
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--d0-term-fg);
}

.d0-code-note {
  margin: 0;
  padding: 10px 14px;
  font-size: 13px;
  line-height: 1.5;
  color: var(--d0-text-2);
  background: var(--d0-surface);
  border-top: 1px solid var(--d0-border);
}

/* Footprint ledger */
.d0-ledger {
  border-top: 1px solid var(--d0-border);
  margin-bottom: 20px;
}

.d0-ledger-row {
  display: grid;
  grid-template-columns: minmax(160px, 1.4fr) minmax(110px, 0.9fr) minmax(0, 2fr);
  gap: 16px;
  align-items: baseline;
  padding: 14px 8px;
  border-bottom: 1px solid var(--d0-border);
}

.d0-ledger-label {
  font-weight: 600;
  color: var(--d0-text);
  font-size: 14.5px;
}

.d0-ledger-value {
  font-family: var(--d0-font-mono);
  font-size: 15px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--d0-accent);
}

.d0-ledger-note {
  font-size: 13.5px;
  color: var(--d0-muted);
}

.d0-takeaway {
  margin: 0 0 16px;
  max-width: 72ch;
  font-size: 14.5px;
  line-height: 1.6;
  color: var(--d0-text-2);
}

/* CTA bottom band */
.d0-cta-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr);
  gap: 28px;
  align-items: center;
}

.d0-cta-links {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.d0-cta-links .d0-btn {
  min-height: 44px;
  justify-content: flex-start;
}

@media (max-width: 960px) {
  .d0-hero-grid,
  .d0-split,
  .d0-cta-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 720px) {
  .d0-container {
    padding: 0 16px;
  }

  .d0-rack-grid {
    grid-template-columns: 1fr;
  }

  .d0-hero-specs {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .d0-ledger-row {
    grid-template-columns: 1fr auto;
    gap: 4px 12px;
  }

  .d0-ledger-note {
    grid-column: 1 / -1;
  }

  .d0-btn {
    min-height: 44px;
  }
}
</style>
