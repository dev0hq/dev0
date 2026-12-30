<template>
  <figure class="d0-arch" aria-label="dev0 layered architecture diagram">
    <svg
      viewBox="0 0 880 486"
      role="img"
      aria-labelledby="d0-arch-title d0-arch-desc"
      xmlns="http://www.w3.org/2000/svg"
    >
      <title id="d0-arch-title">dev0 Architecture Layers</title>
      <desc id="d0-arch-desc">
        Layered dependency diagram showing main.go, internal/app shell and backend modules,
        subsystems, core/foundation packages, Wails v3 bindings and streams, and the Svelte 5
        frontend shell.
      </desc>
      <defs>
        <marker
          id="d0-arrow"
          viewBox="0 0 10 10"
          refX="8"
          refY="5"
          markerWidth="6"
          markerHeight="6"
          orient="auto-start-reverse"
        >
          <path d="M 1 1 L 9 5 L 1 9 z" class="d0-arrow-head" />
        </marker>
      </defs>

      <!-- Rack grid background -->
      <rect x="0" y="0" width="880" height="486" rx="8" class="d0-arch-canvas" />
      <line x1="24" y1="34" x2="824" y2="34" class="d0-rack-rule" />
      <circle cx="846" cy="34" r="5" class="d0-status-dot" />
      <text x="24" y="24" class="d0-arch-eyebrow">ACYCLIC PACKAGE DAG · ENFORCED BY DEPGUARD</text>

      <!-- Frontend row -->
      <rect x="24" y="56" width="388" height="72" rx="6" class="d0-box" />
      <text x="42" y="80" class="d0-box-title">frontend/src</text>
      <text x="42" y="100" class="d0-box-sub">App.svelte shell + auto-discovered modules/*</text>
      <text x="42" y="116" class="d0-box-meta">Svelte 5 · TypeScript · CSS tokens</text>

      <rect x="468" y="56" width="388" height="72" rx="6" class="d0-box d0-box-accent" />
      <text x="486" y="80" class="d0-box-title">frontend/bindings + HandleStream</text>
      <text x="486" y="100" class="d0-box-sub">wails3 generated TS RPC · binary/JSON streams</text>
      <text x="486" y="116" class="d0-box-meta">pty:local · pty:ssh · logs:live · redis:pubsub</text>

      <!-- main.go & internal/app row -->
      <rect x="24" y="168" width="246" height="98" rx="6" class="d0-box" />
      <text x="42" y="194" class="d0-box-title">main.go</text>
      <text x="42" y="214" class="d0-box-sub">Wails v3 bootstrap &amp; CSP</text>
      <text x="42" y="234" class="d0-box-meta">--cli · --sync-hosts · --mcp</text>
      <text x="42" y="250" class="d0-box-meta">dev0d (IPC v11) · --in-process</text>

      <rect x="304" y="168" width="552" height="98" rx="6" class="d0-box" />
      <text x="322" y="194" class="d0-box-title">internal/app</text>
      <text x="322" y="214" class="d0-box-sub">
        ShellAPI, RuntimeAPI, ModuleHost, tray, hotkeys, updater, streams
      </text>
      <text x="322" y="234" class="d0-box-meta">
        13 modules: services · sites · workspaces · logs · ssh · remotes · db
      </text>
      <text x="322" y="250" class="d0-box-meta">
        redis · http · reviews · terminal · settings · plugins (opt-in)
      </text>

      <!-- Subsystems row -->
      <rect x="24" y="306" width="556" height="106" rx="6" class="d0-box" />
      <text x="42" y="330" class="d0-box-title">Subsystems (internal/*)</text>
      <text x="42" y="352" class="d0-box-sub">
        services · vhosts · gitlocal · db · redisx · ssh · httpclient
      </text>
      <text x="42" y="372" class="d0-box-sub">
        githost · share · pty · downloader · phpmgr · mailpit · doctor
      </text>
      <text x="42" y="394" class="d0-box-meta">
        ports · editors · importer · logs · scaffold (cannot import internal/app)
      </text>

      <!-- Core & Foundation -->
      <rect x="616" y="306" width="240" height="106" rx="6" class="d0-box d0-box-teal" />
      <text x="634" y="330" class="d0-box-title">Core &amp; Foundation</text>
      <text x="634" y="352" class="d0-box-sub">config v9 · store · mcpcore</text>
      <line x1="634" y1="364" x2="838" y2="364" class="d0-inner-rule" />
      <text x="634" y="382" class="d0-box-meta">Pure (zero internal/* imports):</text>
      <text x="634" y="399" class="d0-box-sub">registry · fsutil · winproc</text>

      <!-- Arrows -->
      <line x1="412" y1="92" x2="462" y2="92" class="d0-edge" marker-end="url(#d0-arrow)" />
      <line x1="662" y1="128" x2="662" y2="162" class="d0-edge" marker-end="url(#d0-arrow)" />
      <line x1="270" y1="217" x2="298" y2="217" class="d0-edge" marker-end="url(#d0-arrow)" />
      <line x1="440" y1="266" x2="440" y2="300" class="d0-edge" marker-end="url(#d0-arrow)" />
      <line x1="736" y1="266" x2="736" y2="300" class="d0-edge" marker-end="url(#d0-arrow)" />
      <line x1="580" y1="359" x2="610" y2="359" class="d0-edge" marker-end="url(#d0-arrow)" />

      <!-- Footer legend -->
      <text x="24" y="446" class="d0-box-meta">
        Arrows denote import/call direction. The privileged UAC helper (--sync-hosts) runs in an isolated
      </text>
      <text x="24" y="464" class="d0-box-meta">
        one-shot process launched only when explicitly requested by the user.
      </text>
    </svg>
  </figure>
</template>

<style scoped>
.d0-arch {
  margin: 20px 0 24px;
}

.d0-arch svg {
  display: block;
  width: 100%;
  height: auto;
  border: 1px solid var(--d0-border);
  border-radius: 8px;
}

.d0-arch-canvas {
  fill: var(--d0-term-bg);
}

.d0-rack-rule {
  stroke: var(--d0-border);
  stroke-width: 1;
}

.d0-inner-rule {
  stroke: color-mix(in srgb, var(--d0-teal) 28%, var(--d0-border));
  stroke-width: 1;
}

.d0-status-dot {
  fill: var(--d0-teal);
}

.d0-arch-eyebrow {
  fill: var(--d0-muted);
  font-family: var(--d0-font-mono);
  font-size: 11px;
  font-weight: 500;
  letter-spacing: 0.08em;
}

.d0-box {
  fill: var(--d0-surface);
  stroke: var(--d0-border-strong);
  stroke-width: 1.25;
}

.d0-box-accent {
  fill: var(--d0-accent-bg);
  stroke: var(--d0-accent-border);
}

.d0-box-teal {
  fill: var(--d0-teal-bg);
  stroke: color-mix(in srgb, var(--d0-teal) 45%, var(--d0-border));
}

.d0-box-title {
  fill: var(--d0-text);
  font-family: var(--d0-font-mono);
  font-size: 14px;
  font-weight: 600;
}

.d0-box-sub {
  fill: var(--d0-text-2);
  font-family: var(--d0-font-ui);
  font-size: 12.5px;
}

.d0-box-meta {
  fill: var(--d0-muted);
  font-family: var(--d0-font-mono);
  font-size: 11px;
}

.d0-edge {
  stroke: var(--d0-muted);
  stroke-width: 1.5;
  fill: none;
}

.d0-arrow-head {
  fill: var(--d0-muted);
}
</style>
