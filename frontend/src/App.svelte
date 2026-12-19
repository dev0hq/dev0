<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './components/Icon.svelte';
  import TitleBar from './components/TitleBar.svelte';
  import LogDrawer from './components/LogDrawer.svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import DoctorModal from './components/DoctorModal.svelte';
  import MailpitModal from './components/MailpitModal.svelte';
  import ToastStack from './components/ToastStack.svelte';
  import { accentInkFor, loadPref, savePref, type ToastItem } from './lib/ui';
  import ServicesView from './views/ServicesView.svelte';
  import SitesView from './views/SitesView.svelte';
  import LogsView from './views/LogsView.svelte';
  import SshView from './views/SshView.svelte';
  import DatabaseView from './views/DatabaseView.svelte';
  import HttpView from './views/HttpView.svelte';
  import RedisView from './views/RedisView.svelte';
  import ReviewsView from './views/ReviewsView.svelte';
  import TerminalView from './views/TerminalView.svelte';
  import SettingsView from './views/SettingsView.svelte';
  import { MODULE_REGISTRY, type CommandEntry } from './lib/modules';
  import { backend } from './lib/backend';
  import type {
    BootstrapPayload,
    Config,
    LogEntry,
    ServiceStatus,
    ShareTunnelInfo,
    Site,
    ThemeMode,
    WatcherStatus,
  } from './lib/types';

  const KEEP_ALIVE_IDS = new Set(MODULE_REGISTRY.filter((m) => m.keepAlive).map((m) => m.id));

  let payload = $state<BootstrapPayload | null>(null);
  let cfg = $state<Config | null>(null);
  let services = $state<ServiceStatus[]>([]);
  let sites = $state<Site[]>([]);
  let watchers = $state<WatcherStatus[]>([]);
  let shareTunnels = $state<ShareTunnelInfo[]>([]);
  let mailpitUnread = $state(0);
  let logs = $state<LogEntry[]>([]);
  let activeView = $state('services');
  let visitedKeepAlive = $state<Record<string, boolean>>({});
  let paletteOpen = $state(false);
  let mailpitOpen = $state(false);
  let doctorOpen = $state(false);
  let logCollapsed = $state(loadPref('logCollapsed', 'true') === 'true');
  let saveState = $state('');
  let loadError = $state('');
  let toasts = $state<ToastItem[]>([]);
  let toastSeq = 0;
  let localLogSeq = 0;
  let unmounted = false;
  const toastTimers = new Map<number, ReturnType<typeof setTimeout>>();

  $effect(() => {
    const enabled = cfg?.enabledModules;
    if (KEEP_ALIVE_IDS.has(activeView) && (!enabled || enabled.includes(activeView)) && !visitedKeepAlive[activeView]) {
      visitedKeepAlive = { ...visitedKeepAlive, [activeView]: true };
    }
  });

  function clearToastTimer(id: number) {
    const timer = toastTimers.get(id);
    if (timer !== undefined) {
      clearTimeout(timer);
      toastTimers.delete(id);
    }
  }

  function showToast(kind: ToastItem['kind'], message: string) {
    const id = ++toastSeq;
    const next = [...toasts, { id, kind, message }];
    if (next.length > 4) {
      for (const evicted of next.slice(0, next.length - 4)) {
        clearToastTimer(evicted.id);
      }
      toasts = next.slice(-4);
    } else {
      toasts = next;
    }
    const timer = setTimeout(() => {
      toastTimers.delete(id);
      toasts = toasts.filter((t) => t.id !== id);
    }, 3200);
    toastTimers.set(id, timer);
  }

  function dismissToast(id: number) {
    clearToastTimer(id);
    toasts = toasts.filter((t) => t.id !== id);
  }

  function toggleLogs() {
    logCollapsed = !logCollapsed;
    savePref('logCollapsed', String(logCollapsed));
  }

  function pushLog(source: string, level: string, message: string) {
    const ts = new Date().toTimeString().slice(0, 8);
    logs = [{ id: -++localLogSeq, ts, source, level, message, raw: message }, ...logs.slice(0, 149)];
    if (level === 'ok' || level === 'err' || level === 'warn') {
      showToast(level, message);
    }
  }

  function applyAppearance(nextCfg: Config) {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const resolved = nextCfg.theme === 'system' ? (mq.matches ? 'dark' : 'light') : nextCfg.theme;
    const root = document.documentElement;
    root.dataset.resolvedTheme = resolved;
    root.dataset.density = nextCfg.density;
    root.style.setProperty('--ui-font-size', `${nextCfg.fontSize}px`);
    if (nextCfg.accentOverride && /^#[0-9a-fA-F]{6}$/.test(nextCfg.accentOverride)) {
      root.style.setProperty('--accent', nextCfg.accentOverride);
      root.style.setProperty('--accent-ink', accentInkFor(nextCfg.accentOverride));
    } else {
      root.style.removeProperty('--accent');
      root.style.removeProperty('--accent-ink');
    }
    try {
      localStorage.setItem('dev0-theme', nextCfg.theme);
    } catch {
      // Ignore restricted storage.
    }
  }

  const visibleModules = $derived.by(() => {
    const enabled = new Set(cfg?.enabledModules ?? MODULE_REGISTRY.map((m) => m.id));
    enabled.add('settings');
    return MODULE_REGISTRY.filter((m) => enabled.has(m.id));
  });

  const topModules = $derived(visibleModules.filter((m) => !m.pinnedBottom));
  const bottomModules = $derived(visibleModules.filter((m) => m.pinnedBottom));
  const runningServices = $derived(services.filter((s) => s.status === 'running').length);
  const conflictServices = $derived(services.filter((s) => s.status === 'conflict').length);

  const commands = $derived.by<CommandEntry[]>(() => {
    const navCmds = visibleModules.map((m) => ({
      id: `nav-${m.id}`,
      label: `Open ${m.label}`,
      group: 'Module',
      action: () => selectView(m.id),
    }));
    const themeCmds = (['system', 'dark', 'light'] as ThemeMode[]).map((mode) => ({
      id: `theme-${mode}`,
      label: `Theme: ${mode[0].toUpperCase() + mode.slice(1)}`,
      group: 'Appearance',
      action: () => setTheme(mode),
    }));
    return [
      ...navCmds,
      ...themeCmds,
      { id: 'reload-svc', label: 'Reload services.d manifests', group: 'Services', action: () => backend.reloadManifests().then((s) => (services = s)) },
      { id: 'refresh-sites', label: 'Refresh discovered sites', group: 'Sites', action: refreshSitesState },
      { id: 'run-doctor', label: 'Run dev0 doctor diagnostics', group: 'Diagnostics', action: () => (doctorOpen = true) },
      { id: 'open-mailpit', label: 'Open Mailpit inbox viewer', group: 'Tools', action: () => (mailpitOpen = true) },
      { id: 'open-base', label: 'Open dev0 config folder', group: 'Directory', action: () => backend.openPath('base') },
      { id: 'open-services', label: 'Open services.d folder', group: 'Directory', action: () => backend.openPath('services') },
    ];
  });

  async function selectView(id: string) {
    activeView = id;
    await backend.saveLastView(id);
  }

  async function setTheme(mode: ThemeMode) {
    if (!cfg) return;
    cfg = { ...cfg, theme: mode };
    applyAppearance(cfg);
    await handleSaveConfig(cfg, `Theme set to ${mode}`);
  }

  function sitesConfigChanged(prev: Config | null, next: Config): boolean {
    if (!prev) return true;
    if (prev.tld !== next.tld) return true;
    if (prev.wwwRoots.length !== next.wwwRoots.length) return true;
    return prev.wwwRoots.some((r, i) => r !== next.wwwRoots[i]);
  }

  function syncKeptAliveModules(nextCfg: Config) {
    const enabled = new Set(nextCfg.enabledModules);
    const nextVisited: Record<string, boolean> = {};
    for (const id of Object.keys(visitedKeepAlive)) {
      if (enabled.has(id)) nextVisited[id] = visitedKeepAlive[id];
    }
    visitedKeepAlive = nextVisited;
    if (activeView !== 'settings' && !enabled.has(activeView)) {
      selectView('services');
    }
  }

  async function handleSaveConfig(next: Config, note = 'Settings saved') {
    saveState = 'Saving';
    const prev = cfg;
    try {
      const saved = await backend.saveConfig(next);
      if (unmounted) return;
      cfg = saved;
      applyAppearance(saved);
      syncKeptAliveModules(saved);
      saveState = note;
      pushLog('config', 'ok', note);
      if (sitesConfigChanged(prev, saved)) {
        await refreshSites();
      }
    } catch (err) {
      if (unmounted) return;
      saveState = String(err);
      pushLog('config', 'err', String(err));
    }
  }

  function toggleModule(id: string) {
    if (!cfg || id === 'settings') return;
    const set = new Set(cfg.enabledModules);
    if (set.has(id)) {
      if (set.size <= 2) return;
      set.delete(id);
    } else {
      set.add(id);
    }
    const nextCfg = { ...cfg, enabledModules: Array.from(set) };
    cfg = nextCfg;
    syncKeptAliveModules(nextCfg);
  }

  const inFlight = new Map<string, Promise<void>>();
  function runDeduped(key: string, task: () => Promise<void>): Promise<void> {
    const existing = inFlight.get(key);
    if (existing) return existing;
    const p = task().finally(() => inFlight.delete(key));
    inFlight.set(key, p);
    return p;
  }

  const refreshSites = () =>
    runDeduped('sites', async () => {
      try {
        const next = await backend.listSites();
        if (!unmounted) sites = next;
      } catch (err) {
        if (!unmounted) pushLog('sites', 'err', String(err));
      }
    });

  const refreshWatchers = () =>
    runDeduped('watchers', async () => {
      try {
        const next = await backend.listWatchers();
        if (!unmounted) watchers = next;
      } catch (err) {
        if (!unmounted) pushLog('watchers', 'err', String(err));
      }
    });

  const refreshTunnels = () =>
    runDeduped('tunnels', async () => {
      try {
        const next = await backend.listShareTunnels();
        if (!unmounted) shareTunnels = next;
      } catch (err) {
        if (!unmounted) pushLog('share', 'err', String(err));
      }
    });

  const refreshMailpit = () =>
    runDeduped('mailpit', async () => {
      try {
        const next = await backend.mailpitUnread();
        if (!unmounted) mailpitUnread = next;
      } catch {
        // Mailpit may be stopped; keep the last known count.
      }
    });

  async function refreshSitesState() {
    await Promise.all([refreshSites(), refreshWatchers(), refreshTunnels(), refreshMailpit()]);
  }

  async function clearAllLogs() {
    await backend.clearLogs();
    logs = [];
  }

  onMount(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onScheme = () => { if (cfg && cfg.theme === 'system') applyAppearance(cfg); };
    mq.addEventListener('change', onScheme);

    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
      } else if ((e.ctrlKey || e.metaKey) && e.key === '`') {
        e.preventDefault();
        toggleLogs();
      }
    };
    window.addEventListener('keydown', onKey);

    (async () => {
      try {
        const boot = await backend.bootstrap();
        if (unmounted) return;
        payload = boot;
        cfg = boot.config;
        services = boot.services;
        sites = boot.sites;
        watchers = boot.watchers;
        shareTunnels = boot.shareTunnels;
        mailpitUnread = boot.mailpitUnread;
        logs = boot.logs;
        activeView = boot.lastView || 'services';
        applyAppearance(boot.config);
      } catch (err) {
        if (unmounted) return;
        loadError = String(err);
      }
    })();

    return () => {
      unmounted = true;
      for (const timer of toastTimers.values()) clearTimeout(timer);
      toastTimers.clear();
      mq.removeEventListener('change', onScheme);
      window.removeEventListener('keydown', onKey);
    };
  });
</script>

<div class="window">
  <TitleBar
    ready={Boolean(payload)}
    theme={cfg?.theme}
    minimizeToTray={cfg?.minimizeToTray ?? true}
    onSelectView={selectView}
    onOpenDoctor={() => (doctorOpen = true)}
    onToggleLogs={toggleLogs}
    onOpenPalette={() => (paletteOpen = true)}
    onSetTheme={setTheme}
  />

  {#if loadError}
    <div class="fatal"><h1>Startup failed</h1><p>{loadError}</p></div>
  {:else if !payload || !cfg}
    <div class="shell log-collapsed" aria-busy="true" aria-label="Loading dev0">
      <div class="rail">
        {#each [1, 2, 3, 4, 5, 6] as n (n)}
          <div class="skel" style="width:42px;height:42px;border-radius:6px;"></div>
        {/each}
      </div>
      <main class="main">
        <div class="page-head">
          <div style="display:flex;flex-direction:column;gap:8px;width:45%;">
            <div class="skel" style="height:26px;width:140px;"></div>
            <div class="skel" style="height:14px;width:100%;"></div>
          </div>
          <div class="actions">
            <div class="skel" style="height:34px;width:96px;"></div>
            <div class="skel" style="height:34px;width:88px;"></div>
          </div>
        </div>
        <div class="summary-strip">
          {#each [1, 2, 3, 4] as n (n)}
            <div class="metric" style="display:flex;flex-direction:column;gap:8px;">
              <div class="skel" style="height:12px;width:62%;"></div>
              <div class="skel" style="height:22px;width:44%;"></div>
              <div class="skel" style="height:12px;width:78%;"></div>
            </div>
          {/each}
        </div>
        <div class="table-wrap" style="padding:14px;display:flex;flex-direction:column;gap:12px;">
          {#each [1, 2, 3, 4, 5, 6] as n (n)}
            <div class="skel" style="height:24px;width:100%;"></div>
          {/each}
        </div>
      </main>
      <section class="log-drawer-skel">
        <div class="log-head-skel"><div class="skel" style="height:12px;width:110px;"></div></div>
      </section>
    </div>
    <footer class="statusbar">
      <div class="skel" style="height:10px;width:180px;"></div>
      <div class="skel" style="height:10px;width:120px;"></div>
    </footer>
  {:else}
    <div class="shell" class:log-collapsed={logCollapsed}>
      <nav class="rail" aria-label="Primary modules">
        {#each topModules as mod (mod.id)}
          <button
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            title={mod.label}
            aria-label={mod.label}
            onclick={() => selectView(mod.id)}
          >
            <Icon name={mod.icon} size={18} />
          </button>
        {/each}
        <div class="rail-spacer"></div>
        {#each bottomModules as mod (mod.id)}
          <button
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            title={mod.label}
            aria-label={mod.label}
            onclick={() => selectView(mod.id)}
          >
            <Icon name={mod.icon} size={18} />
          </button>
        {/each}
      </nav>

      <main class="main">
        {#if activeView === 'services'}
          <ServicesView
            {services}
            bindAddress={cfg.bindAddress}
            tld={cfg.tld}
            safeMode={cfg.safeModeDefault}
            {mailpitUnread}
            onUpdate={(next) => (services = next)}
            onLog={pushLog}
          />
        {:else if activeView === 'sites'}
          <SitesView {sites} {watchers} {shareTunnels} defaultEditor={cfg.defaultEditor} onRefresh={refreshSitesState} onLog={pushLog} onOpenPaths={() => selectView('settings')} />
        {:else if activeView === 'logs'}
          <LogsView liveLogs={logs} onClear={clearAllLogs} />
        {:else if activeView === 'database'}
          <DatabaseView onLog={pushLog} />
        {:else if activeView === 'redis'}
          <RedisView onLog={pushLog} />
        {:else if activeView === 'http'}
          <HttpView {sites} onLog={pushLog} />
        {:else if activeView === 'reviews'}
          <ReviewsView {sites} onLog={pushLog} />
        {:else if activeView === 'settings'}
          <SettingsView
            {cfg}
            paths={payload.paths}
            version={payload.version}
            platform={payload.platform}
            goVersion={payload.goVersion}
            onApplyAppearance={applyAppearance}
            onSave={(next) => handleSaveConfig(next)}
            onImported={async (next) => {
              cfg = next;
              syncKeptAliveModules(next);
              services = await backend.listServices();
              await refreshSitesState();
            }}
            onToggleModule={toggleModule}
            onLog={pushLog}
            {saveState}
          />
        {/if}

        {#if visitedKeepAlive.ssh}
          <div class="view-keep" class:hidden={activeView !== 'ssh'}>
            <SshView onLog={pushLog} />
          </div>
        {/if}
        {#if visitedKeepAlive.terminal}
          <div class="view-keep" class:hidden={activeView !== 'terminal'}>
            <TerminalView {sites} />
          </div>
        {/if}
      </main>

      <LogDrawer {logs} collapsed={logCollapsed} onOpenLogs={() => selectView('logs')} onToggle={toggleLogs} />
    </div>

    <footer class="statusbar">
      <div class="status-group">
        <button class="status-link status-ok" type="button" onclick={() => selectView('services')}>{runningServices}/{services.length} running</button>
        <button class="status-link" type="button" onclick={() => selectView('sites')}>{sites.length} sites</button>
        <button class="status-link" type="button" onclick={() => (mailpitOpen = true)}>Mailpit: {mailpitUnread} unread</button>
      </div>
      <div class="status-group">
        {#if conflictServices > 0}<span class="status-warn">{conflictServices} port conflict</span>{/if}
        <span>Theme: {cfg.theme}</span>
        <span>{payload.goVersion}</span>
      </div>
    </footer>
  {/if}
</div>

<CommandPalette open={paletteOpen} {commands} onClose={() => (paletteOpen = false)} />
<MailpitModal open={mailpitOpen} onClose={() => (mailpitOpen = false)} onChanged={refreshMailpit} onLog={pushLog} />
<DoctorModal open={doctorOpen} onClose={() => (doctorOpen = false)} />
<ToastStack items={toasts} onDismiss={dismissToast} />

<style>
  .window { display: grid; grid-template-rows: 40px 1fr 28px; height: 100dvh; background: var(--bg); border: 1px solid var(--border); overflow: hidden; }
  .shell { display: grid; grid-template-columns: 60px 1fr; grid-template-rows: 1fr 148px; min-height: 0; }
  .shell.log-collapsed { grid-template-rows: 1fr 40px; }
  .rail { grid-row: 1 / 3; background: var(--bg-deep); border-right: 1px solid var(--border); display: flex; flex-direction: column; align-items: center; padding: 10px 0; gap: 6px; overflow-y: auto; }
  .rail-btn { width: 42px; height: 42px; flex: none; border-radius: 6px; display: grid; place-items: center; color: var(--muted); }
  .rail-btn:hover { background: var(--surface); color: var(--text); }
  .rail-btn.active { background: var(--accent-bg); color: var(--accent); border: 1px solid var(--accent-border); }
  .rail-spacer { flex: 1; }

  .main { grid-row: 1 / 2; overflow-y: auto; padding: 18px 24px 24px; display: flex; flex-direction: column; gap: 16px; min-width: 0; }
  .view-keep { display: flex; flex-direction: column; flex: 1; min-height: 0; gap: 16px; }
  .view-keep.hidden { display: none; }

  .log-drawer-skel { grid-column: 2 / -1; background: var(--bg-deep); border-top: 1px solid var(--border); }
  .log-head-skel { min-height: 40px; display: flex; align-items: center; padding: 6px 14px; background: var(--bg-ctx); }

  .statusbar { display: flex; align-items: center; justify-content: space-between; padding: 0 14px; background: var(--bg-deep); border-top: 1px solid var(--border); font-family: var(--font-mono); font-size: 12px; color: var(--muted); }
  .status-group { display: flex; align-items: center; gap: 16px; }
  .status-ok { color: var(--teal); }
  .status-warn { color: var(--accent); }
  .status-link { font-family: var(--font-mono); font-size: 12px; color: inherit; }
  .status-link:hover { text-decoration: underline; }
  .fatal { padding: 40px; color: var(--text-2); }

  @media (max-width: 980px) {
    .shell { grid-template-columns: 56px 1fr; }
  }
</style>
