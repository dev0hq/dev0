<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import QuickAppModal from './sites/QuickAppModal.svelte';
  import SiteWatchersPanel from './sites/SiteWatchersPanel.svelte';
  import { coreApi, runtimeApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { servicesApi } from '../modules/services/api';
  import { sitesApi } from '../modules/sites/api';
  import { terminalApi } from '../modules/terminal/api';
  import { copyText } from '../lib/ui';
  import type { EditorInfo, PHPVersion, ShareTunnelInfo, Site, WatcherStatus } from '../lib/types';

  interface Props {
    sites: Site[];
    watchers: WatcherStatus[];
    shareTunnels: ShareTunnelInfo[];
    defaultEditor?: string;
    tld?: string;
    wwwRoot?: string;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
    onOpenPaths: () => void;
    onJumpTerminal?: (path: string) => void;
    onJumpHttp?: (url: string) => void;
    onJumpLogs?: () => void;
  }

  type EditorMode = 'env' | 'hosts' | 'manifest' | 'vhost' | 'gitdiff';

  let {
    sites,
    watchers,
    shareTunnels,
    defaultEditor = '',
    tld = 'test',
    wwwRoot = '',
    onRefresh,
    onLog,
    onOpenPaths,
    onJumpTerminal,
    onJumpHttp,
    onJumpLogs,
  }: Props = $props();

  let selected = $state<Site | null>(null);
  let editorMode = $state<EditorMode>('env');
  let siteQuery = $state('');
  let gitBranches = $state.raw<string[]>([]);
  let targetBranch = $state('');
  let worktreeName = $state('');
  let editorText = $state('');
  let savedEnvSnapshot = $state('');
  let envLoading = $state(false);
  let envLoadError = $state('');
  let statusMsg = $state('');
  let statusError = $state(false);
  let watcherName = $state('dev');
  let watcherCmd = $state('npm run dev');
  let shareProvider = $state('cloudflared');

  let editors = $state.raw<EditorInfo[]>([]);
  let phpVersions = $state.raw<PHPVersion[]>([]);
  let pickedEditorId = $state('');
  let editorSeq = 0;
  let branchesSeq = 0;

  // Quick App modal state
  let quickOpen = $state(false);
  let regOpen = $state(false);
  let regDomain = $state('');
  let regPath = $state('');
  let regRuntime = $state('php');
  let regPort = $state(0);
  let regTLS = $state(true);
  let regBusy = $state(false);
  let qaName = $state('');
  let qaTemplate = $state('php');
  let qaPHP = $state('');
  let qaEditor = $state('');
  let qaCreateDB = $state(false);
  let qaDBEngine = $state('sqlite');
  let qaTLS = $state(true);
  let qaBusy = $state(false);
  let confirmMigrateSite = $state<Site | null>(null);
  let pendingDiscard = $state<{ title: string; message: string; confirmLabel: string; run: () => void } | null>(null);

  const envDirty = $derived(
    editorMode === 'env' && selected !== null && !envLoading && !envLoadError && editorText !== savedEnvSnapshot,
  );
  const isReadOnly = $derived(editorMode !== 'env' || envLoading || Boolean(envLoadError));
  const foundEditors = $derived(editors.filter((e) => e.found));
  const selectedWatchers = $derived(selected ? watchers.filter((w) => w.site === selected?.name) : []);
  const selectedShareTunnels = $derived(selected ? shareTunnels.filter((t) => t.site === selected?.domain) : []);
  const resolvedEditor = $derived.by(() => {
    const want = pickedEditorId || selected?.manifest?.editor || defaultEditor;
    return foundEditors.find((e) => e.id === want) ?? foundEditors[0] ?? null;
  });

  const filteredSites = $derived.by(() => {
    const q = siteQuery.trim().toLowerCase();
    if (!q) return sites;
    return sites.filter((s) => {
      return (
        s.domain.toLowerCase().includes(q) ||
        s.name.toLowerCase().includes(q) ||
        s.runtime.toLowerCase().includes(q) ||
        (s.git.branch || '').toLowerCase().includes(q)
      );
    });
  });

  const editorAriaLabel = $derived.by(() => {
    if (editorMode === 'hosts') return 'Windows hosts block preview (read-only)';
    if (editorMode === 'gitdiff') return `Git diff for ${selected?.name ?? 'site'} (read-only)`;
    if (editorMode === 'vhost') return `Nginx vhost for ${selected?.domain ?? 'site'} (read-only)`;
    if (editorMode === 'manifest') return `.dev0.json manifest for ${selected?.name ?? 'site'} (read-only)`;
    return `.env file for ${selected?.domain ?? 'site'}`;
  });

  $effect(() => {
    const currentSites = sites;
    untrack(() => {
      if (currentSites.length === 0) {
        if (selected !== null) {
          editorSeq++;
          branchesSeq++;
          selected = null;
          editorText = '';
          savedEnvSnapshot = '';
          envLoading = false;
          envLoadError = '';
          gitBranches = [];
          statusMsg = '';
          statusError = false;
        }
        return;
      }
      if (!selected) {
        void selectSite(currentSites[0]);
        return;
      }
      const updated = currentSites.find((s) => s.domain === selected?.domain);
      if (!updated) {
        void selectSite(currentSites[0]);
      } else if (updated !== selected) {
        selected = updated;
      }
    });
  });

  function setStatus(msg: string, isErr = false) {
    statusMsg = msg;
    statusError = isErr;
  }

  function guardEnvDirty(title: string, message: string, run: () => void) {
    if (envDirty) {
      pendingDiscard = { title, message, confirmLabel: 'Discard changes', run };
      return;
    }
    run();
  }

  async function loadMeta(force = false) {
    const needEditors = force || editors.length === 0;
    const needPHP = force || phpVersions.length === 0;
    const [edRes, phpRes] = await Promise.allSettled([
      needEditors
        ? cachedFetch('meta:editors', 60_000, () => runtimeApi.listEditors(), force)
        : Promise.resolve(editors),
      needPHP
        ? cachedFetch('meta:phpVersions', 60_000, () => runtimeApi.listPHPVersions(), force)
        : Promise.resolve(phpVersions),
    ]);
    if (needEditors) {
      if (edRes.status === 'fulfilled') {
        editors = edRes.value;
      } else {
        editors = [];
        onLog('sites', 'warn', `Failed to list editors: ${String(edRes.reason)}`);
      }
    }
    if (needPHP) {
      if (phpRes.status === 'fulfilled') {
        phpVersions = phpRes.value;
      } else {
        phpVersions = [];
        onLog('sites', 'warn', `Failed to list PHP versions: ${String(phpRes.reason)}`);
      }
    }
  }

  function openQuickApp() {
    if (editors.length === 0 || phpVersions.length === 0) {
      void loadMeta(false);
    }
    quickOpen = true;
  }

  async function loadEnvForSite(site: Site) {
    const seq = ++editorSeq;
    editorMode = 'env';
    editorText = '';
    savedEnvSnapshot = '';
    envLoadError = '';
    envLoading = true;
    setStatus(`Loading .env for ${site.domain}…`, false);
    try {
      const text = await sitesApi.readSiteEnv(site.path);
      if (seq !== editorSeq) return;
      editorText = text;
      savedEnvSnapshot = text;
      envLoadError = '';
      setStatus(site.hasEnv ? `Loaded ${site.path}\\.env` : 'No .env file yet. Save to create one.', false);
    } catch (err) {
      if (seq !== editorSeq) return;
      editorText = '';
      savedEnvSnapshot = '';
      envLoadError = String(err);
      setStatus(String(err), true);
      onLog('sites', 'err', `Failed to read .env for ${site.domain}: ${String(err)}`);
    } finally {
      if (seq === editorSeq) envLoading = false;
    }
  }

  async function selectSite(site: Site) {
    const bSeq = ++branchesSeq;
    selected = site;
    pickedEditorId = '';
    void loadEnvForSite(site);
    if (site.git.isRepo) {
      try {
        const branches = await sitesApi.gitBranches(site.path);
        if (bSeq !== branchesSeq) return;
        gitBranches = branches;
        targetBranch = site.git.branch;
      } catch (err) {
        if (bSeq !== branchesSeq) return;
        gitBranches = [];
        onLog('git', 'warn', `Failed to load branches for ${site.domain}: ${String(err)}`);
      }
    } else {
      gitBranches = [];
      targetBranch = '';
    }
  }

  function requestSelectSite(site: Site) {
    if (selected?.domain === site.domain) return;
    guardEnvDirty(
      'Discard unsaved .env changes?',
      `Switching to ${site.domain} will discard your unsaved edits to ${selected?.domain ?? 'this site'}'s .env file.`,
      () => void selectSite(site),
    );
  }

  function requestMode(mode: EditorMode) {
    if (mode === editorMode && mode !== 'hosts') return;
    const apply = () => {
      if (mode === 'env' && selected) {
        void loadEnvForSite(selected);
      } else if (mode === 'gitdiff') {
        void showGitDiff();
      } else if (mode === 'vhost') {
        void showVhost();
      } else if (mode === 'manifest') {
        showManifest();
      } else if (mode === 'hosts') {
        void openHostsPreview();
      }
    };
    if (mode === editorMode) {
      apply();
      return;
    }
    guardEnvDirty(
      'Discard unsaved .env changes?',
      `Switching tabs will discard your unsaved edits to ${selected?.domain ?? 'this site'}'s .env file.`,
      apply,
    );
  }

  async function syncAllVhosts() {
    try {
      const res = await sitesApi.syncVhostsNow(true);
      onLog(
        'vhosts',
        res.validated ? 'ok' : 'warn',
        `Wrote ${res.sitesCount} vhosts (validated=${res.validated}, reloaded=${res.reloaded})`,
      );
      setStatus(res.testOutput || `Wrote configs to ${res.nginxDir}`, !res.validated);
    } catch (err) {
      setStatus(String(err), true);
      onLog('vhosts', 'err', String(err));
    }
  }

  async function showGitDiff() {
    if (!selected) return;
    const site = selected;
    const seq = ++editorSeq;
    editorMode = 'gitdiff';
    envLoading = false;
    envLoadError = '';
    try {
      const diff = (await sitesApi.gitDiff(site.path)) || '(working tree clean)';
      if (seq !== editorSeq) return;
      editorText = diff;
      setStatus(`Git diff for ${site.name} (read-only)`, false);
    } catch (err) {
      if (seq !== editorSeq) return;
      editorText = '';
      setStatus(String(err), true);
      onLog('git', 'err', String(err));
    }
  }

  async function runGitAction(label: string, fn: () => Promise<string>): Promise<boolean> {
    try {
      const out = await fn();
      onLog('git', 'ok', `${label}: ${(out || 'done').trim().slice(0, 140)}`);
      onRefresh();
      return true;
    } catch (err) {
      onLog('git', 'err', String(err));
      return false;
    }
  }

  async function saveEnv() {
    if (!selected || editorMode !== 'env' || envLoading || envLoadError) return;
    try {
      const bak = await sitesApi.writeSiteEnv(selected.path, editorText);
      savedEnvSnapshot = editorText;
      setStatus(bak ? `Saved with backup ${bak}` : 'Saved .env', false);
      onLog('sites', 'ok', `saved .env for ${selected.domain}`);
      onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      onLog('sites', 'err', String(err));
    }
  }

  async function copySiteUrl(site: Site) {
    const url = `${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`;
    const ok = await copyText(url);
    onLog('sites', ok ? 'ok' : 'err', ok ? `Copied ${url}` : `Failed to copy ${url}`);
  }

  async function openHostsPreview() {
    const seq = ++editorSeq;
    editorMode = 'hosts';
    envLoading = false;
    envLoadError = '';
    try {
      const text = await sitesApi.previewHostsBlock();
      if (seq !== editorSeq) return;
      editorText = text;
      setStatus('Read-only preview of managed # BEGIN DEV0 block. Click Sync hosts (UAC) to apply.', false);
    } catch (err) {
      if (seq !== editorSeq) return;
      editorText = '';
      setStatus(String(err), true);
      onLog('hosts', 'err', String(err));
    }
  }

  async function showVhost() {
    if (!selected) return;
    const site = selected;
    const seq = ++editorSeq;
    editorMode = 'vhost';
    envLoading = false;
    envLoadError = '';
    try {
      const text = await sitesApi.renderSiteNginxVhost(site.domain);
      if (seq !== editorSeq) return;
      editorText = text;
      setStatus(`Generated Nginx vhost for ${site.domain} (read-only)`, false);
    } catch (err) {
      if (seq !== editorSeq) return;
      editorText = '';
      setStatus(String(err), true);
      onLog('vhosts', 'err', String(err));
    }
  }

  function isSafeHostname(domain: string): boolean {
    const d = domain.trim();
    if (!d || d.length > 253) return false;
    return /^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/.test(d);
  }

  function openSelectedSite() {
    if (!selected) return;
    if (!isSafeHostname(selected.domain)) {
      onLog('sites', 'err', `Blocked unsafe site domain: ${selected.domain}`);
      return;
    }
    const scheme = selected.tlsEnabled ? 'https' : 'http';
    void coreApi.openURL(`${scheme}://${selected.domain}`).catch((e) => onLog('sites', 'err', String(e)));
  }

  function showManifest() {
    if (!selected) return;
    editorSeq++;
    editorMode = 'manifest';
    envLoading = false;
    envLoadError = '';
    editorText = selected.manifest
      ? JSON.stringify(selected.manifest, null, 2)
      : JSON.stringify(
          {
            name: selected.name,
            runtime: selected.runtime,
            phpVersion: phpVersions[0]?.version ?? '8.3',
            editor: defaultEditor || foundEditors[0]?.id || 'vscode',
            services: ['nginx', 'php'],
            watchers: [{ name: 'dev', command: 'npm run dev' }],
          },
          null,
          2,
        );
    setStatus('Per-project .dev0.json manifest preview (read-only)', false);
  }

  async function enableTLS(site: Site) {
    try {
      await sitesApi.enableSiteTLS(site.domain);
      setStatus(`Local cert created for ${site.domain}`, false);
      onLog('tls', 'ok', `Local cert created for ${site.domain}`);
      onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      onLog('tls', 'err', String(err));
    }
  }

  async function submitQuickApp() {
    const trimmed = qaName.trim();
    if (!/^[a-z0-9][a-z0-9-]*$/.test(trimmed)) return;
    qaBusy = true;
    try {
      const res = await sitesApi.quickCreateApp({
        name: trimmed,
        template: qaTemplate,
        phpVersion: qaPHP,
        editor: qaEditor,
        createDb: qaCreateDB,
        dbEngine: qaDBEngine,
        enableTls: qaTLS,
      });
      onLog('sites', 'ok', `${res.domain} created${res.notes ? ` — ${res.notes}` : ''}`);
      qaName = '';
      quickOpen = false;
      onRefresh();
    } catch (err) {
      onLog('sites', 'err', String(err));
    } finally {
      qaBusy = false;
    }
  }

  async function openEditor(id?: string) {
    if (!selected) return;
    try {
      await runtimeApi.openInEditor(selected.path, id ?? pickedEditorId);
    } catch (err) {
      onLog('editor', 'err', String(err));
    }
  }

  async function openShell() {
    if (!selected) return;
    try {
      await runtimeApi.openStackShell(selected.path);
    } catch (err) {
      onLog('shell', 'err', String(err));
    }
  }

  async function startWatcher() {
    if (!selected || !watcherCmd.trim()) return;
    try {
      await servicesApi.startWatcher(selected.name, watcherName || 'dev', watcherCmd, selected.path);
      onRefresh();
    } catch (err) {
      onLog('watchers', 'err', String(err));
    }
  }

  async function startShare() {
    if (!selected) return;
    const localUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`;
    try {
      await sitesApi.startShareTunnel(selected.domain, shareProvider, localUrl);
      onRefresh();
    } catch (err) {
      onLog('share', 'err', String(err));
    }
  }

  async function submitRegisterSite() {
    const dom = regDomain.trim().toLowerCase();
    const p = regPath.trim();
    if (!dom || !p) return;
    regBusy = true;
    try {
      await sitesApi.registerSite({
        id: '',
        domain: dom,
        path: p,
        runtime: regRuntime,
        proxyPort: regRuntime === 'proxy' ? Number(regPort) || 3000 : 0,
        tlsEnabled: regTLS,
      });
      onLog('sites', 'ok', `Registered site ${dom}`);
      regDomain = '';
      regPath = '';
      regPort = 0;
      regOpen = false;
      onRefresh();
    } catch (err) {
      onLog('sites', 'err', String(err));
    } finally {
      regBusy = false;
    }
  }

  async function removeManualSite(site: Site) {
    try {
      await sitesApi.removeRegisteredSite(site.id);
      onLog('sites', 'ok', `Removed registered site ${site.domain}`);
      onRefresh();
    } catch (err) {
      onLog('sites', 'err', String(err));
    }
  }

  async function runQuickTask(label: string, command: string, target: Site | null = selected) {
    if (!target) return;
    try {
      const res = await terminalApi.runLocalCommand(target.path, command);
      onLog('sites', res.exitCode === 0 ? 'ok' : 'warn', `${label}: exit ${res.exitCode} (${res.durationMs} ms)`);
      if (res.output) {
        setStatus(res.output.trim(), res.exitCode !== 0);
      }
    } catch (err) {
      setStatus(String(err), true);
      onLog('sites', 'err', String(err));
    }
  }

  onMount(() => {
    void loadMeta(false);
  });
</script>

<div class="page-head">
  <div>
    <h1>Sites</h1>
    <p class="page-sub">
      Auto-discovered .{tld} projects with Git badges, TLS, .env, .dev0.json, watchers, and editor/shell launchers.
    </p>
  </div>
  <div class="actions">
    <button class="btn btn-primary" type="button" onclick={openQuickApp}>
      <Icon name="plus" size={14} />
      <span>Quick App</span>
    </button>
    <button class="btn" type="button" onclick={() => (regOpen = !regOpen)}>
      {regOpen ? 'Close register' : 'Register site'}
    </button>
    <button
      class="btn"
      type="button"
      onclick={() =>
        sitesApi
          .trustLocalCA()
          .then(() => onLog('tls', 'ok', 'Root CA trusted'))
          .catch((e) => onLog('tls', 'err', String(e)))}
    >
      Trust Root CA (UAC)
    </button>
    <button class="btn" type="button" onclick={syncAllVhosts}>Sync vhosts</button>
    <button class="btn" type="button" onclick={() => requestMode('hosts')}>Preview hosts</button>
    <button
      class="btn"
      type="button"
      onclick={() =>
        sitesApi
          .syncHostsElevated()
          .then(() => onLog('hosts', 'ok', 'Synced Windows hosts file'))
          .catch((e) => onLog('hosts', 'err', String(e)))}
    >
      Sync hosts (UAC)
    </button>
  </div>
</div>

{#if regOpen}
  <form
    class="panel"
    style="padding:14px 16px;display:flex;flex-wrap:wrap;gap:8px;align-items:center;"
    onsubmit={(e) => {
      e.preventDefault();
      void submitRegisterSite();
    }}
  >
    <input
      type="text"
      aria-label="Site domain"
      placeholder="app.{tld}"
      bind:value={regDomain}
      style="flex:1;min-width:150px;height:var(--input-h-sm);padding:0 10px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
    />
    <input
      type="text"
      aria-label="Site folder path"
      placeholder="C:\Projects\my-app"
      bind:value={regPath}
      style="flex:2;min-width:200px;height:var(--input-h-sm);padding:0 10px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
    />
    <button
      class="btn btn-sm"
      type="button"
      onclick={async () => {
        const picked = await coreApi.pickDirectory('Select site folder', wwwRoot);
        if (picked) regPath = picked;
      }}
    >
      Browse…
    </button>
    <select
      aria-label="Site runtime"
      bind:value={regRuntime}
      style="height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
    >
      <option value="php">php</option>
      <option value="proxy">proxy</option>
      <option value="static">static</option>
    </select>
    {#if regRuntime === 'proxy'}
      <input
        type="number"
        aria-label="Proxy port"
        placeholder="3000"
        bind:value={regPort}
        style="width:90px;height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
      />
    {/if}
    <label style="display:inline-flex;align-items:center;gap:4px;font-size:0.8571rem;">
      <input type="checkbox" bind:checked={regTLS} />
      <span>TLS</span>
    </label>
    <button class="btn btn-sm btn-primary" type="submit" disabled={regBusy || !regDomain.trim() || !regPath.trim()}>
      {regBusy ? 'Saving…' : 'Save site'}
    </button>
  </form>
{/if}

{#if selected}
  {@const siteUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`}
  <div class="launch-bar">
    <strong class="mono">{selected.domain}</strong>
    {#if selected.manual}
      <button class="btn btn-sm" type="button" onclick={() => selected && void removeManualSite(selected)}>
        Unregister
      </button>
    {/if}
    <div class="actions" style="margin-left:auto;flex-wrap:wrap;">
      <button class="btn btn-sm" type="button" onclick={openSelectedSite}>Browser</button>
      <button
        class="btn btn-sm"
        type="button"
        onclick={() => {
          if (selected) {
            void coreApi.openAbsoluteDir(selected.path).catch((e) => onLog('sites', 'err', String(e)));
          }
        }}
      >
        Explorer
      </button>
      <button class="btn btn-sm" type="button" onclick={openShell}>Stack Shell</button>
      {#if onJumpTerminal}
        <button
          class="btn btn-sm"
          type="button"
          title="Open Terminal at {selected.path}"
          onclick={() => selected && onJumpTerminal(selected.path)}
        >
          Terminal
        </button>
      {/if}
      {#if onJumpHttp}
        <button
          class="btn btn-sm"
          type="button"
          title="Open HTTP tester with {siteUrl}"
          onclick={() => onJumpHttp(siteUrl)}
        >
          HTTP
        </button>
      {/if}
      {#if onJumpLogs}
        <button class="btn btn-sm" type="button" title="Open Logs view" onclick={onJumpLogs}>Logs</button>
      {/if}
      <div class="ed-split">
        <button class="btn btn-sm btn-primary" type="button" onclick={() => openEditor()}>
          Open in {resolvedEditor?.name ?? 'Editor'}
        </button>
        {#if foundEditors.length > 1}
          <select
            class="ed-pick"
            aria-label="Choose editor"
            value={pickedEditorId || resolvedEditor?.id || ''}
            onchange={(e) => {
              pickedEditorId = (e.currentTarget as HTMLSelectElement).value;
              void openEditor(pickedEditorId);
            }}
          >
            {#each foundEditors as ed (ed.id)}
              <option value={ed.id}>{ed.name}</option>
            {/each}
          </select>
        {/if}
      </div>
      <button
        class="btn btn-sm"
        type="button"
        onclick={() => {
          invalidateCache('meta:editors');
          invalidateCache('meta:phpVersions');
          onRefresh();
          void loadMeta(true);
        }}
      >
        Refresh
      </button>
    </div>
  </div>
{/if}

<div class="split-2">
  <div class="table-wrap sites-wrap">
    {#if sites.length > 0}
      <div class="sites-filter">
        <input
          class="filter-input"
          type="text"
          aria-label="Filter sites"
          placeholder="Filter by domain, runtime, or branch…"
          bind:value={siteQuery}
        />
        {#if siteQuery}
          <button class="btn btn-sm" type="button" onclick={() => (siteQuery = '')}>Clear</button>
        {/if}
        <span class="mono muted filter-count">{filteredSites.length} / {sites.length}</span>
      </div>
    {/if}

    {#if sites.length === 0}
      <div class="empty">
        <p style="margin:0 0 12px;">No project folders found in your configured root directories.</p>
        <div class="actions">
          <button class="btn btn-primary" type="button" onclick={onOpenPaths}>Add project folder in Settings</button>
          <button class="btn" type="button" onclick={openQuickApp}>Create Quick App</button>
        </div>
      </div>
    {:else if filteredSites.length === 0}
      <div class="empty">
        <p style="margin:0 0 12px;">No sites match “{siteQuery}”.</p>
        <button class="btn btn-sm" type="button" onclick={() => (siteQuery = '')}>Clear filter</button>
      </div>
    {:else}
      <table>
        <thead>
          <tr><th>Domain</th><th>Runtime</th><th>Git</th><th>TLS</th><th style="text-align:right;">Actions</th></tr>
        </thead>
        <tbody>
          {#each filteredSites as site (site.domain)}
            <tr
              class:sel={selected?.domain === site.domain}
              onclick={(e) => {
                if ((e.target as HTMLElement | null)?.closest('button, a, input, select')) return;
                requestSelectSite(site);
              }}
            >
              <td>
                <button
                  class="site-row-btn"
                  type="button"
                  aria-pressed={selected?.domain === site.domain}
                  onclick={() => requestSelectSite(site)}
                >
                  <strong>{site.domain}</strong>
                </button>
              </td>
              <td class="mono muted">
                {site.runtime}{site.manifest?.phpVersion ? ` php${site.manifest.phpVersion}` : ''}{site.proxyPort
                  ? ` :${site.proxyPort}`
                  : ''}
              </td>
              <td>
                {#if site.git.isRepo}
                  <span class="badge {site.git.dirty > 0 ? 'warn' : 'ok'}">{site.git.branch} ({site.git.summary})</span>
                {:else}
                  <span class="badge off">No Git</span>
                {/if}
              </td>
              <td><span class="badge {site.tlsEnabled ? 'ok' : 'off'}">{site.tlsEnabled ? 'HTTPS' : 'HTTP'}</span></td>
              <td style="text-align:right;">
                <div class="actions" style="justify-content:flex-end;">
                  <button
                    class="btn btn-sm"
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      void copySiteUrl(site);
                    }}
                  >
                    Copy URL
                  </button>
                  <button
                    class="btn btn-sm"
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      void enableTLS(site);
                    }}
                  >
                    {site.tlsEnabled ? 'Renew TLS' : 'Enable TLS'}
                  </button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>

  <div class="panel">
    <div class="panel-head editor-head">
      <div class="tab-bar" role="group" aria-label="Site inspector mode">
        <button
          class="tab-btn"
          class:active={editorMode === 'env'}
          type="button"
          aria-pressed={editorMode === 'env'}
          onclick={() => requestMode('env')}
        >
          .env
        </button>
        {#if selected?.git.isRepo}
          <button
            class="tab-btn"
            class:active={editorMode === 'gitdiff'}
            type="button"
            aria-pressed={editorMode === 'gitdiff'}
            onclick={() => requestMode('gitdiff')}
          >
            Diff
          </button>
        {/if}
        <button
          class="tab-btn"
          class:active={editorMode === 'vhost'}
          type="button"
          aria-pressed={editorMode === 'vhost'}
          onclick={() => requestMode('vhost')}
        >
          Vhost
        </button>
        <button
          class="tab-btn"
          class:active={editorMode === 'manifest'}
          type="button"
          aria-pressed={editorMode === 'manifest'}
          onclick={() => requestMode('manifest')}
        >
          .dev0.json
        </button>
        <button
          class="tab-btn"
          class:active={editorMode === 'hosts'}
          type="button"
          aria-pressed={editorMode === 'hosts'}
          onclick={() => requestMode('hosts')}
        >
          Hosts
        </button>
      </div>
      <div class="actions">
        {#if envDirty}<span class="badge warn">Unsaved</span>{/if}
        {#if editorMode !== 'env'}<span class="badge off">Read-only</span>{/if}
        {#if editorMode === 'env' && selected}
          <button
            class="btn btn-sm btn-primary"
            type="button"
            disabled={envLoading || Boolean(envLoadError)}
            onclick={saveEnv}
          >
            Save .env
          </button>
        {/if}
      </div>
    </div>
    <textarea
      class="editor"
      aria-label={editorAriaLabel}
      spellcheck="false"
      readonly={isReadOnly}
      bind:value={editorText}
      onkeydown={(e) => {
        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
          e.preventDefault();
          if (editorMode === 'env' && !envLoading && !envLoadError && selected) {
            void saveEnv();
          }
        }
      }}></textarea>
    <div class="status-note" class:is-error={statusError} role="status">{statusMsg}</div>
  </div>
</div>

{#if selected}
  <SiteWatchersPanel
    {selected}
    watchers={selectedWatchers}
    shareTunnels={selectedShareTunnels}
    {watcherName}
    {watcherCmd}
    {gitBranches}
    {targetBranch}
    {worktreeName}
    {shareProvider}
    onWatcherNameChange={(v) => (watcherName = v)}
    onWatcherCmdChange={(v) => (watcherCmd = v)}
    onStartWatcher={startWatcher}
    onTargetBranchChange={(v) => (targetBranch = v)}
    onWorktreeNameChange={(v) => (worktreeName = v)}
    onShareProviderChange={(v) => (shareProvider = v)}
    onStartShare={startShare}
    onRunQuickTask={runQuickTask}
    onConfirmMigrate={(target) => (confirmMigrateSite = target)}
    onRunGitAction={runGitAction}
    {onRefresh}
    {onLog}
  />
{/if}

<QuickAppModal
  open={quickOpen}
  {qaName}
  {qaTemplate}
  {qaPHP}
  {qaEditor}
  {qaTLS}
  {qaCreateDB}
  {qaDBEngine}
  {qaBusy}
  {tld}
  {wwwRoot}
  {phpVersions}
  {foundEditors}
  onClose={() => {
    if (!qaBusy) quickOpen = false;
  }}
  onSubmit={submitQuickApp}
  onNameChange={(v) => (qaName = v)}
  onTemplateChange={(v) => (qaTemplate = v)}
  onPHPChange={(v) => (qaPHP = v)}
  onEditorChange={(v) => (qaEditor = v)}
  onTLSChange={(v) => (qaTLS = v)}
  onCreateDBChange={(v) => (qaCreateDB = v)}
  onDBEngineChange={(v) => (qaDBEngine = v)}
/>

<ConfirmModal
  open={confirmMigrateSite !== null}
  title="Run database migrations?"
  message={`Run "php artisan migrate" in "${confirmMigrateSite?.domain ?? ''}"?`}
  detail={confirmMigrateSite?.path ?? ''}
  confirmLabel="Run migrate"
  danger={true}
  onCancel={() => (confirmMigrateSite = null)}
  onConfirm={() => {
    const tgt = confirmMigrateSite;
    confirmMigrateSite = null;
    if (tgt) void runQuickTask('artisan migrate', 'php artisan migrate', tgt);
  }}
/>

<ConfirmModal
  open={pendingDiscard !== null}
  title={pendingDiscard?.title ?? 'Discard unsaved changes?'}
  message={pendingDiscard?.message ?? ''}
  confirmLabel={pendingDiscard?.confirmLabel ?? 'Discard'}
  danger={true}
  onCancel={() => (pendingDiscard = null)}
  onConfirm={() => {
    const next = pendingDiscard;
    pendingDiscard = null;
    next?.run();
  }}
/>

<style>
  .launch-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
    padding: var(--panel-pad);
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
  }
  .ed-split {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .ed-pick {
    height: 28px;
    padding: 0 6px;
    border-radius: 4px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .split-2 {
    display: grid;
    grid-template-columns: 1.3fr 1fr;
    gap: 16px;
    min-width: 0;
  }
  .sites-wrap {
    min-width: 0;
  }
  .sites-filter {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 6px 10px;
    border-bottom: 1px solid var(--border);
  }
  .filter-input {
    flex: 1;
    min-width: 0;
    height: 30px;
    padding: 0 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  .filter-count {
    font-size: 0.8571rem;
    flex: none;
  }
  tr.sel {
    background: var(--surface-2);
  }
  tbody tr {
    cursor: pointer;
  }
  .site-row-btn {
    text-align: left;
    color: inherit;
    padding: 2px 4px;
    margin: -2px -4px;
    border-radius: 4px;
  }
  .site-row-btn:hover {
    text-decoration: underline;
  }
  .editor-head {
    flex-wrap: wrap;
    gap: 8px;
  }
  .tab-bar {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }
  .tab-btn {
    height: 28px;
    padding: 0 10px;
    border-radius: 4px;
    font-size: 0.8571rem;
    font-weight: 500;
    color: var(--text-2);
    border: 1px solid transparent;
  }
  .tab-btn:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .tab-btn.active {
    background: var(--accent-bg);
    color: var(--accent);
    border-color: var(--accent-border);
    font-weight: 600;
  }
  .editor {
    width: 100%;
    min-height: 220px;
    border: none;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--text);
    padding: 12px 14px;
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    resize: vertical;
  }
  .status-note {
    padding: 10px 14px;
    font-size: 0.9286rem;
    color: var(--muted);
  }
  .status-note.is-error {
    color: var(--red);
  }
  .empty {
    padding: 20px;
    color: var(--muted);
    font-size: 1rem;
  }
  @media (max-width: 1220px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
