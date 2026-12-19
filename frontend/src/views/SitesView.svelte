<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import QuickAppModal from './sites/QuickAppModal.svelte';
  import SiteWatchersPanel from './sites/SiteWatchersPanel.svelte';
  import { backend } from '../lib/backend';
  import { copyText } from '../lib/ui';
  import type { EditorInfo, PHPVersion, ShareTunnelInfo, Site, WatcherStatus } from '../lib/types';

  interface Props {
    sites: Site[];
    watchers: WatcherStatus[];
    shareTunnels: ShareTunnelInfo[];
    defaultEditor?: string;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
    onOpenPaths: () => void;
  }

  let { sites, watchers, shareTunnels, defaultEditor = '', onRefresh, onLog, onOpenPaths }: Props = $props();
  let selected = $state<Site | null>(null);
  let editorMode = $state<'env' | 'hosts' | 'manifest' | 'vhost' | 'gitdiff'>('env');
  let gitBranches = $state<string[]>([]);
  let targetBranch = $state('');
  let worktreeName = $state('');
  let editorText = $state('');
  let savedEnvSnapshot = $state('');
  let statusMsg = $state('');
  let watcherName = $state('dev');
  let watcherCmd = $state('npm run dev');
  let shareProvider = $state('cloudflared');

  let editors = $state<EditorInfo[]>([]);
  let phpVersions = $state<PHPVersion[]>([]);
  let pickedEditorId = $state('');
  let editorSeq = 0;
  let branchesSeq = 0;

  // Quick App modal state
  let quickOpen = $state(false);
  let qaName = $state('');
  let qaTemplate = $state('php');
  let qaPHP = $state('');
  let qaEditor = $state('');
  let qaCreateDB = $state(false);
  let qaDBEngine = $state('sqlite');
  let qaTLS = $state(true);
  let qaBusy = $state(false);
  let confirmMigrateSite = $state<Site | null>(null);

  const envDirty = $derived(editorMode === 'env' && selected !== null && editorText !== savedEnvSnapshot);
  const foundEditors = $derived(editors.filter((e) => e.found));
  const selectedWatchers = $derived(selected ? watchers.filter((w) => w.site === selected?.name) : []);
  const selectedShareTunnels = $derived(selected ? shareTunnels.filter((t) => t.site === selected?.domain) : []);
  const resolvedEditor = $derived.by(() => {
    const want = selected?.manifest?.editor || pickedEditorId || defaultEditor;
    return foundEditors.find((e) => e.id === want) ?? foundEditors[0] ?? null;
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
          gitBranches = [];
          statusMsg = '';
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

  async function loadMeta(force = true) {
    if (force || editors.length === 0) {
      try {
        editors = await backend.listEditors();
      } catch {
        editors = [];
      }
    }
    if (force || phpVersions.length === 0) {
      try {
        phpVersions = await backend.listPHPVersions();
      } catch {
        phpVersions = [];
      }
    }
  }

  function openQuickApp() {
    if (editors.length === 0 || phpVersions.length === 0) {
      void loadMeta(false);
    }
    quickOpen = true;
  }

  async function selectSite(site: Site) {
    const seq = ++editorSeq;
    const bSeq = ++branchesSeq;
    selected = site;
    editorMode = 'env';
    pickedEditorId = site.manifest?.editor || defaultEditor || '';
    try {
      const text = await backend.readSiteEnv(site.path);
      if (seq !== editorSeq) return;
      editorText = text;
      savedEnvSnapshot = text;
      statusMsg = site.hasEnv ? `Loaded ${site.path}\\.env` : 'No .env file yet. Save to create one.';
    } catch (err) {
      if (seq !== editorSeq) return;
      statusMsg = String(err);
    }
    if (site.git.isRepo) {
      try {
        const branches = await backend.gitBranches(site.path);
        if (bSeq !== branchesSeq) return;
        gitBranches = branches;
        targetBranch = site.git.branch;
      } catch {
        if (bSeq !== branchesSeq) return;
        gitBranches = [];
      }
    } else {
      gitBranches = [];
    }
  }

  async function syncAllVhosts() {
    try {
      const res = await backend.syncVhostsNow(true);
      onLog('vhosts', res.validated ? 'ok' : 'warn', `Wrote ${res.sitesCount} vhosts (validated=${res.validated}, reloaded=${res.reloaded})`);
      statusMsg = res.testOutput || `Wrote configs to ${res.nginxDir}`;
    } catch (err) {
      onLog('vhosts', 'err', String(err));
    }
  }

  async function showGitDiff() {
    if (!selected) return;
    const site = selected;
    const seq = ++editorSeq;
    editorMode = 'gitdiff';
    try {
      const diff = (await backend.gitDiff(site.path)) || '(working tree clean)';
      if (seq !== editorSeq) return;
      editorText = diff;
      statusMsg = `Git diff for ${site.name}`;
    } catch (err) {
      if (seq !== editorSeq) return;
      statusMsg = String(err);
    }
  }

  async function runGitAction(label: string, fn: () => Promise<string>) {
    try {
      const out = await fn();
      onLog('git', 'ok', `${label}: ${(out || 'done').trim().slice(0, 140)}`);
      onRefresh();
    } catch (err) {
      onLog('git', 'err', String(err));
    }
  }

  async function saveEnv() {
    if (!selected) return;
    try {
      const bak = await backend.writeSiteEnv(selected.path, editorText);
      savedEnvSnapshot = editorText;
      statusMsg = bak ? `Saved with backup ${bak}` : 'Saved .env';
      onLog('sites', 'ok', `saved .env for ${selected.domain}`);
      onRefresh();
    } catch (err) {
      statusMsg = String(err);
      onLog('sites', 'err', String(err));
    }
  }

  async function copySiteUrl(site: Site) {
    const url = `${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`;
    if (await copyText(url)) onLog('sites', 'ok', `Copied ${url}`);
  }

  async function openHostsPreview() {
    const seq = ++editorSeq;
    editorMode = 'hosts';
    try {
      const text = await backend.previewHostsBlock();
      if (seq !== editorSeq) return;
      editorText = text;
      statusMsg = 'Read-only preview of managed # BEGIN DEV0 block. Click Sync hosts (UAC) to apply.';
    } catch (err) {
      if (seq !== editorSeq) return;
      statusMsg = String(err);
    }
  }

  async function showVhost() {
    if (!selected) return;
    const site = selected;
    const seq = ++editorSeq;
    editorMode = 'vhost';
    try {
      const text = await backend.renderSiteNginxVhost(site.domain);
      if (seq !== editorSeq) return;
      editorText = text;
      statusMsg = `Generated Nginx vhost for ${site.domain}`;
    } catch (err) {
      if (seq !== editorSeq) return;
      statusMsg = String(err);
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
    void backend.openURL(`${scheme}://${selected.domain}`).catch((e) => onLog('sites', 'err', String(e)));
  }

  function showManifest() {
    if (!selected) return;
    editorSeq++;
    editorMode = 'manifest';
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
          2
        );
    statusMsg = 'Per-project .dev0.json manifest preview';
  }

  async function enableTLS(site: Site) {
    try {
      await backend.enableSiteTLS(site.domain);
      statusMsg = `Local cert created for ${site.domain}`;
      onRefresh();
    } catch (err) {
      onLog('tls', 'err', String(err));
    }
  }

  async function submitQuickApp() {
    if (!qaName.trim()) return;
    qaBusy = true;
    try {
      const res = await backend.quickCreateApp({
        name: qaName.trim(),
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
      await backend.openInEditor(selected.path, id ?? pickedEditorId);
    } catch (err) {
      onLog('editor', 'err', String(err));
    }
  }

  async function openShell() {
    if (!selected) return;
    try {
      await backend.openStackShell(selected.path);
    } catch (err) {
      onLog('shell', 'err', String(err));
    }
  }

  async function startWatcher() {
    if (!selected || !watcherCmd.trim()) return;
    try {
      await backend.startWatcher(selected.name, watcherName || 'dev', watcherCmd, selected.path);
      onRefresh();
    } catch (err) {
      onLog('watcher', 'err', String(err));
    }
  }

  async function startShare() {
    if (!selected) return;
    const localUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`;
    try {
      await backend.startShareTunnel(selected.domain, shareProvider, localUrl);
      onRefresh();
    } catch (err) {
      onLog('share', 'err', String(err));
    }
  }

  async function runQuickTask(label: string, command: string, target: Site | null = selected) {
    if (!target) return;
    try {
      const res = await backend.runLocalCommand(target.path, command);
      onLog('sites', res.exitCode === 0 ? 'ok' : 'warn', `${label}: exit ${res.exitCode} (${res.durationMs} ms)`);
      if (res.output) statusMsg = res.output.trim().slice(0, 260);
    } catch (err) {
      onLog('sites', 'err', String(err));
    }
  }

  onMount(loadMeta);
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && quickOpen) quickOpen = false;
  }}
/>

<div class="page-head">
  <div>
    <h1>Sites</h1>
    <p class="page-sub">Auto-discovered .test projects with Git badges, TLS, .env, .dev0.json, watchers, and editor/shell launchers.</p>
  </div>
  <div class="actions">
    <button class="btn btn-primary" type="button" onclick={openQuickApp}>+ Quick App</button>
    <button class="btn" type="button" onclick={() => backend.trustLocalCA().then(() => onLog('tls', 'ok', 'Root CA trusted')).catch((e) => onLog('tls', 'err', String(e)))}>
      Trust Root CA
    </button>
    <button class="btn" type="button" onclick={syncAllVhosts}>Sync vhosts</button>
    <button class="btn" type="button" onclick={openHostsPreview}>Preview hosts</button>
    <button class="btn" type="button" onclick={() => backend.syncHostsElevated().catch((e) => onLog('hosts', 'err', String(e)))}>
      Sync hosts (UAC)
    </button>
  </div>
</div>

{#if selected}
  <div class="launch-bar">
    <strong class="mono">{selected.domain}</strong>
    <div class="actions" style="margin-left:auto;flex-wrap:wrap;">
      <button class="btn btn-sm" type="button" onclick={openSelectedSite}>Browser</button>
      <button class="btn btn-sm" type="button" onclick={() => selected && backend.openAbsoluteDir(selected.path)}>Explorer</button>
      <button class="btn btn-sm" type="button" onclick={openShell}>Stack Shell</button>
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
              openEditor(pickedEditorId);
            }}
          >
            {#each foundEditors as ed (ed.id)}
              <option value={ed.id}>{ed.name}</option>
            {/each}
          </select>
        {/if}
      </div>
      <button class="btn btn-sm" type="button" onclick={onRefresh}>Refresh</button>
    </div>
  </div>
{/if}

<div class="split-2">
  <div class="table-wrap">
    {#if sites.length === 0}
      <div class="empty">
        <p style="margin:0 0 12px;">No project folders found in your configured root directories.</p>
        <div class="actions">
          <button class="btn btn-primary" type="button" onclick={onOpenPaths}>Add project folder in Settings</button>
          <button class="btn" type="button" onclick={openQuickApp}>Create Quick App</button>
        </div>
      </div>
    {:else}
      <table>
        <thead>
          <tr><th>Domain</th><th>Runtime</th><th>Git</th><th>TLS</th><th style="text-align:right;">Actions</th></tr>
        </thead>
        <tbody>
          {#each sites as site (site.domain)}
            <tr class:sel={selected?.domain === site.domain} onclick={() => selectSite(site)}>
              <td><strong>{site.domain}</strong></td>
              <td class="mono muted">{site.runtime}{site.manifest?.phpVersion ? ` php${site.manifest.phpVersion}` : ''}{site.proxyPort ? ` :${site.proxyPort}` : ''}</td>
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
                  <button class="btn btn-sm" type="button" onclick={(e) => { e.stopPropagation(); copySiteUrl(site); }}>Copy URL</button>
                  <button class="btn btn-sm" type="button" onclick={(e) => { e.stopPropagation(); enableTLS(site); }}>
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
    <div class="panel-head">
      <span>{editorMode === 'hosts' ? 'Windows hosts block' : editorMode === 'gitdiff' ? `${selected?.name ?? ''} git diff` : editorMode === 'vhost' ? `${selected?.domain ?? ''} Nginx vhost` : editorMode === 'manifest' ? `${selected?.name ?? ''} .dev0.json` : `${selected?.domain ?? 'Site'} .env`}</span>
      <div class="actions">
        {#if envDirty}<span class="badge warn">Unsaved</span>{/if}
        {#if selected?.git.isRepo}
          <button class="btn btn-sm" type="button" onclick={showGitDiff}>Diff</button>
        {/if}
        <button class="btn btn-sm" type="button" onclick={showVhost}>Vhost</button>
        <button class="btn btn-sm" type="button" onclick={showManifest}>.dev0.json</button>
        {#if editorMode === 'env' && selected}
          <button class="btn btn-sm btn-primary" type="button" onclick={saveEnv}>Save .env</button>
        {/if}
      </div>
    </div>
    <textarea class="editor" readonly={editorMode === 'hosts' || editorMode === 'vhost' || editorMode === 'gitdiff'} bind:value={editorText}></textarea>
    <div class="status-note">{statusMsg}</div>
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
  {phpVersions}
  {foundEditors}
  onClose={() => (quickOpen = false)}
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

<style>
  .launch-bar { display: flex; align-items: center; gap: 12px; padding: 10px 14px; border: 1px solid var(--border); border-radius: 6px; background: var(--surface); }
  .ed-split { display: inline-flex; align-items: center; gap: 2px; }
  .ed-pick { height: 28px; padding: 0 6px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }
  .split-2 { display: grid; grid-template-columns: 1.3fr 1fr; gap: 16px; }
  tr.sel { background: var(--surface-2); }
  tbody tr { cursor: pointer; }
  .editor { width: 100%; min-height: 220px; border: none; border-bottom: 1px solid var(--border); background: var(--bg-deep); color: var(--text); padding: 12px 14px; font-family: var(--font-mono); font-size: 13px; resize: vertical; }
  .status-note { padding: 10px 14px; font-size: 13px; color: var(--muted); }
  .empty { padding: 20px; color: var(--muted); font-size: 14px; }
  @media (max-width: 1080px) { .split-2 { grid-template-columns: 1fr; } }
</style>
