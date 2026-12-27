import { coreApi, runtimeApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { copyText } from '../../lib/ui';
import { servicesApi } from '../../modules/services/api';
import { sitesApi, type WorktreeStack } from '../../modules/sites/api';
import { terminalApi } from '../../modules/terminal/api';
import type {
  DNSStatus,
  EditorInfo,
  NodeVersion,
  PHPVersion,
  ProjectTask,
  ShareProviderStatus,
  Site,
  SiteNodeVersion,
} from '../../lib/types';
import type { TunnelStartPayload } from './TunnelAuthModal.svelte';
import { buildManifestPreview, isSafeHostname, type EditorMode, type InspectorTab } from './sitesViewHelpers';

export interface PendingDiscardState {
  title: string;
  message: string;
  confirmLabel: string;
  run: () => void;
}

export interface SitesStateDeps {
  getDefaultEditor: () => string;
  onRefresh: () => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function createSitesState(deps: SitesStateDeps) {
  let selected = $state<Site | null>(null);
  let editorMode = $state<EditorMode>('env');
  let activeTab = $state<InspectorTab>('env');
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
  let shareProviders = $state<string[]>(['cloudflared', 'ngrok', 'zrok', 'localtunnel']);
  let shareProviderStatuses = $state.raw<ShareProviderStatus[]>([]);
  let shareStarting = $state(false);
  let shareError = $state('');
  let tunnelAuthOpen = $state(false);
  let editors = $state.raw<EditorInfo[]>([]);
  let phpVersions = $state.raw<PHPVersion[]>([]);
  let nodeVersions = $state.raw<NodeVersion[]>([]);
  let dnsStatus = $state<DNSStatus>({ running: false, listenAddr: '', port: 5353, tld: 'test', queries: 0 });
  let siteAliases = $state.raw<string[]>([]);
  let aliasesOpen = $state(false);
  let aliasesBusy = $state(false);
  let runtimeBusy = $state(false);
  let siteNodeVersion = $state<SiteNodeVersion>({ version: '', source: '' });
  let siteTasks = $state.raw<ProjectTask[]>([]);
  let tasksLoading = $state(false);
  let pickedEditorId = $state('');
  let worktreeStacks = $state.raw<WorktreeStack[]>([]);
  let worktreeStacksLoading = $state(false);
  let worktreeFilter = $state<'all' | 'worktrees'>('all');
  let worktreeDialogOpen = $state(false);
  let editorSeq = 0;
  let branchesSeq = 0;
  let metaSeq = 0;
  let pendingDiscard = $state<PendingDiscardState | null>(null);

  const envDirty = $derived(
    editorMode === 'env' && selected !== null && !envLoading && !envLoadError && editorText !== savedEnvSnapshot,
  );
  const foundEditors = $derived(editors.filter((e) => e.found));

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

  function syncWithSites(currentSites: Site[]) {
    if (currentSites.length === 0) {
      if (selected !== null) {
        editorSeq++;
        branchesSeq++;
        metaSeq++;
        selected = null;
        editorText = '';
        savedEnvSnapshot = '';
        envLoading = false;
        envLoadError = '';
        gitBranches = [];
        siteAliases = [];
        aliasesOpen = false;
        siteNodeVersion = { version: '', source: '' };
        siteTasks = [];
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
    if (!updated) void selectSite(currentSites[0]);
    else if (updated !== selected) selected = updated;
  }

  async function loadMeta(force = false) {
    const needEditors = force || editors.length === 0;
    const needPHP = force || phpVersions.length === 0;
    const needNode = force || nodeVersions.length === 0;
    const [edRes, phpRes, nodeRes, dnsRes, shareRes] = await Promise.allSettled([
      needEditors
        ? cachedFetch('meta:editors', 60_000, () => runtimeApi.listEditors(), force)
        : Promise.resolve(editors),
      needPHP
        ? cachedFetch('meta:phpVersions', 60_000, () => runtimeApi.listPHPVersions(), force)
        : Promise.resolve(phpVersions),
      needNode
        ? cachedFetch('meta:nodeVersions', 60_000, () => servicesApi.listNodeVersions(), force)
        : Promise.resolve(nodeVersions),
      sitesApi.getDNSStatus(),
      sitesApi.listShareProviderStatuses(),
    ]);
    if (needEditors) {
      if (edRes.status === 'fulfilled') editors = edRes.value;
      else {
        editors = [];
        deps.onLog('sites', 'warn', `Failed to list editors: ${String(edRes.reason)}`);
      }
    }
    if (needPHP) {
      if (phpRes.status === 'fulfilled') phpVersions = phpRes.value;
      else {
        phpVersions = [];
        deps.onLog('sites', 'warn', `Failed to list PHP versions: ${String(phpRes.reason)}`);
      }
    }
    if (needNode) {
      if (nodeRes.status === 'fulfilled') nodeVersions = nodeRes.value;
      else nodeVersions = [];
    }
    if (dnsRes.status === 'fulfilled') {
      dnsStatus = dnsRes.value;
    }
    if (shareRes.status === 'fulfilled' && shareRes.value.length > 0) {
      shareProviderStatuses = shareRes.value;
      shareProviders = shareRes.value.map((s) => s.name);
      const cur = shareRes.value.find((s) => s.name === shareProvider);
      if (!cur || !cur.installed) {
        const firstInstalled = shareRes.value.find((s) => s.installed);
        if (firstInstalled) shareProvider = firstInstalled.name;
      }
    }
  }

  async function loadEnvForSite(site: Site) {
    const seq = ++editorSeq;
    editorMode = 'env';
    activeTab = 'env';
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
      deps.onLog('sites', 'err', `Failed to read .env for ${site.domain}: ${String(err)}`);
    } finally {
      if (seq === editorSeq) envLoading = false;
    }
  }

  async function refreshBranchesFor(site: Site | null) {
    if (!site?.git.isRepo) {
      gitBranches = [];
      targetBranch = '';
      return;
    }
    const bSeq = ++branchesSeq;
    try {
      const branches = await sitesApi.gitBranches(site.path);
      if (bSeq !== branchesSeq) return;
      gitBranches = branches;
      targetBranch = site.git.branch;
    } catch (err) {
      if (bSeq !== branchesSeq) return;
      gitBranches = [];
      deps.onLog('git', 'warn', `Failed to load branches for ${site.domain}: ${String(err)}`);
    }
  }

  async function loadSiteExtras(site: Site) {
    const seq = ++metaSeq;
    siteAliases = site.aliases ?? [];
    siteNodeVersion = { version: '', source: '' };
    siteTasks = [];
    tasksLoading = true;
    const [aliasRes, nodeRes, taskRes] = await Promise.allSettled([
      sitesApi.getSiteAliases(site.id),
      servicesApi.getSiteNodeVersion(site.path),
      sitesApi.listSiteTasks(site.path),
    ]);
    if (seq !== metaSeq) return;
    if (aliasRes.status === 'fulfilled') siteAliases = aliasRes.value;
    if (nodeRes.status === 'fulfilled') siteNodeVersion = nodeRes.value;
    if (taskRes.status === 'fulfilled') siteTasks = taskRes.value;
    tasksLoading = false;
  }

  async function selectSite(site: Site) {
    selected = site;
    pickedEditorId = '';
    aliasesOpen = false;
    shareError = '';
    void loadEnvForSite(site);
    void loadSiteExtras(site);
    await refreshBranchesFor(site);
  }

  function requestSelectSite(site: Site) {
    if (selected?.domain === site.domain) return;
    guardEnvDirty(
      'Discard unsaved .env changes?',
      `Switching to ${site.domain} will discard your unsaved edits to ${selected?.domain ?? 'this site'}'s .env file.`,
      () => void selectSite(site),
    );
  }

  async function loadReadOnlyText(mode: EditorMode, statusOk: string, fetcher: () => Promise<string>, logSrc: string) {
    const seq = ++editorSeq;
    editorMode = mode;
    activeTab = mode;
    envLoading = false;
    envLoadError = '';
    try {
      const text = await fetcher();
      if (seq !== editorSeq) return;
      editorText = text;
      setStatus(statusOk, false);
    } catch (err) {
      if (seq !== editorSeq) return;
      editorText = '';
      setStatus(String(err), true);
      deps.onLog(logSrc, 'err', String(err));
    }
  }

  function showManifest() {
    if (!selected) return;
    editorSeq++;
    editorMode = 'manifest';
    activeTab = 'manifest';
    envLoading = false;
    envLoadError = '';
    editorText = buildManifestPreview(selected, phpVersions, deps.getDefaultEditor(), foundEditors);
    setStatus('Per-project .dev0.json manifest preview (read-only)', false);
  }

  function requestMode(mode: EditorMode) {
    if (mode === editorMode && mode !== 'hosts' && activeTab === mode) return;
    const apply = () => {
      if (mode === 'env' && selected) void loadEnvForSite(selected);
      else if (mode === 'gitdiff' && selected) {
        const s = selected;
        void loadReadOnlyText(
          'gitdiff',
          `Git diff for ${s.name} (read-only)`,
          async () => (await sitesApi.gitDiff(s.path)) || '(working tree clean)',
          'git',
        );
      } else if (mode === 'vhost' && selected) {
        const s = selected;
        void loadReadOnlyText(
          'vhost',
          `Generated Nginx vhost for ${s.domain} (read-only)`,
          () => sitesApi.renderSiteNginxVhost(s.domain),
          'vhosts',
        );
      } else if (mode === 'manifest') showManifest();
      else if (mode === 'hosts') {
        void loadReadOnlyText(
          'hosts',
          'Read-only preview of managed # BEGIN DEV0 block. Use ⋯ → Sync hosts to apply.',
          () => sitesApi.previewHostsBlock(),
          'hosts',
        );
      }
    };
    if (mode === editorMode) {
      activeTab = mode;
      if (mode === 'hosts') apply();
      return;
    }
    guardEnvDirty(
      'Discard unsaved .env changes?',
      `Switching tabs will discard your unsaved edits to ${selected?.domain ?? 'this site'}'s .env file.`,
      apply,
    );
  }

  async function loadWorktreeStacks() {
    worktreeStacksLoading = true;
    try {
      worktreeStacks = await sitesApi.listWorktreeStacks('');
    } catch (err) {
      deps.onLog('worktree', 'warn', `Failed to load worktree stacks: ${String(err)}`);
    } finally {
      worktreeStacksLoading = false;
    }
  }

  function handleTabChange(next: string) {
    const tab = next as InspectorTab;
    if (tab === 'watchers' || tab === 'worktrees' || tab === 'share') {
      activeTab = tab;
      if (tab === 'worktrees') void loadWorktreeStacks();
      return;
    }
    if (tab === 'env' && editorMode === 'env') {
      activeTab = 'env';
      return;
    }
    requestMode(tab);
  }

  async function syncAllVhosts() {
    try {
      const res = await sitesApi.syncVhostsNow(true);
      deps.onLog(
        'vhosts',
        res.validated ? 'ok' : 'warn',
        `Wrote ${res.sitesCount} vhosts (validated=${res.validated}, reloaded=${res.reloaded})`,
      );
      setStatus(res.testOutput || `Wrote configs to ${res.nginxDir}`, !res.validated);
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('vhosts', 'err', String(err));
    }
  }

  async function saveEnv() {
    if (!selected || editorMode !== 'env' || envLoading || envLoadError) return;
    try {
      const bak = await sitesApi.writeSiteEnv(selected.path, editorText);
      savedEnvSnapshot = editorText;
      setStatus(bak ? `Saved with backup ${bak}` : 'Saved .env', false);
      deps.onLog('sites', 'ok', `saved .env for ${selected.domain}`);
      deps.onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('sites', 'err', String(err));
    }
  }

  async function runGitAction(label: string, fn: () => Promise<string>): Promise<boolean> {
    try {
      const out = await fn();
      setStatus(`${label}: ${(out || 'done').trim().slice(0, 140)}`, false);
      deps.onLog('git', 'ok', `${label}: ${(out || 'done').trim().slice(0, 140)}`);
      deps.onRefresh();
      await refreshBranchesFor(selected);
      return true;
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('git', 'err', String(err));
      return false;
    }
  }

  async function trustLocalCA() {
    try {
      await sitesApi.trustLocalCA();
      setStatus('Root CA trusted', false);
      deps.onLog('tls', 'ok', 'Root CA trusted');
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('tls', 'err', String(err));
    }
  }

  async function syncHostsElevated() {
    try {
      await sitesApi.syncHostsElevated();
      setStatus('Synced system hosts file', false);
      deps.onLog('hosts', 'ok', 'Synced system hosts file');
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('hosts', 'err', String(err));
    }
  }

  async function copySiteUrl(site: Site) {
    const url = `${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`;
    const ok = await copyText(url);
    deps.onLog('sites', ok ? 'ok' : 'err', ok ? `Copied ${url}` : `Failed to copy ${url}`);
  }

  function openSelectedSite() {
    if (!selected) return;
    if (!isSafeHostname(selected.domain)) {
      deps.onLog('sites', 'err', `Blocked unsafe site domain: ${selected.domain}`);
      return;
    }
    const scheme = selected.tlsEnabled ? 'https' : 'http';
    void coreApi.openURL(`${scheme}://${selected.domain}`).catch((e) => deps.onLog('sites', 'err', String(e)));
  }

  async function enableTLS(site: Site) {
    try {
      await sitesApi.enableSiteTLS(site.domain);
      setStatus(`Local cert created for ${site.domain}`, false);
      deps.onLog('tls', 'ok', `Local cert created for ${site.domain}`);
      deps.onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('tls', 'err', String(err));
    }
  }

  async function openEditor(id?: string) {
    if (!selected) return;
    try {
      await runtimeApi.openInEditor(selected.path, id ?? pickedEditorId);
    } catch (err) {
      deps.onLog('editor', 'err', String(err));
    }
  }

  async function openShell() {
    if (!selected) return;
    try {
      await runtimeApi.openStackShell(selected.path);
    } catch (err) {
      deps.onLog('shell', 'err', String(err));
    }
  }

  async function startWatcher() {
    if (!selected || !watcherCmd.trim()) return;
    try {
      await servicesApi.startWatcher(selected.name, watcherName || 'dev', watcherCmd, selected.path);
      deps.onRefresh();
    } catch (err) {
      deps.onLog('watchers', 'err', String(err));
    }
  }

  async function startShare() {
    if (!selected || shareStarting) return;
    const localUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`;
    shareStarting = true;
    shareError = '';
    try {
      await sitesApi.startShareTunnel(selected.domain, shareProvider, localUrl);
      deps.onLog('share', 'info', `Starting ${shareProvider} tunnel for ${selected.domain}…`);
    } catch (err) {
      shareError = String(err);
      deps.onLog('share', 'err', String(err));
    } finally {
      shareStarting = false;
      deps.onRefresh();
    }
  }

  async function startShareWithOpts(payload: TunnelStartPayload) {
    if (!selected) return;
    const localUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`;
    shareError = '';
    await sitesApi.startShareWithOptions({
      site: selected.domain,
      provider: payload.provider,
      localUrl,
      subdomain: payload.subdomain || undefined,
      domain: payload.domain || undefined,
    });
    deps.onLog('share', 'info', `Starting ${payload.provider} tunnel for ${selected.domain}…`);
    deps.onRefresh();
  }

  async function openTunnelAuth() {
    try {
      const statuses = await sitesApi.listShareProviderStatuses();
      if (statuses.length > 0) {
        shareProviderStatuses = statuses;
        shareProviders = statuses.map((s) => s.name);
      }
    } catch {
      // keep default provider list
    }
    tunnelAuthOpen = true;
  }

  async function removeManualSite(site: Site) {
    try {
      await sitesApi.removeRegisteredSite(site.id);
      deps.onLog('sites', 'ok', `Removed registered site ${site.domain}`);
      deps.onRefresh();
    } catch (err) {
      deps.onLog('sites', 'err', String(err));
    }
  }

  async function runQuickTask(label: string, command: string, target: Site | null = selected) {
    if (!target) return;
    try {
      const res = await terminalApi.runLocalCommand(target.path, command);
      deps.onLog('sites', res.exitCode === 0 ? 'ok' : 'warn', `${label}: exit ${res.exitCode} (${res.durationMs} ms)`);
      if (res.output) setStatus(res.output.trim(), res.exitCode !== 0);
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('sites', 'err', String(err));
    }
  }

  async function saveSiteAliases(next: string[]): Promise<boolean> {
    if (!selected) return false;
    aliasesBusy = true;
    try {
      await sitesApi.setSiteAliases(selected.id, next);
      siteAliases = next;
      deps.onLog('sites', 'ok', `Updated aliases for ${selected.domain}`);
      deps.onRefresh();
      void loadMeta(false);
      return true;
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('sites', 'err', String(err));
      return false;
    } finally {
      aliasesBusy = false;
    }
  }

  async function setSitePHPVersion(version: string) {
    if (!selected) return;
    runtimeBusy = true;
    try {
      await sitesApi.setSitePHPVersion(selected.path, version);
      deps.onLog(
        'sites',
        'ok',
        version ? `Pinned PHP ${version} for ${selected.domain}` : `Reset PHP version for ${selected.domain}`,
      );
      deps.onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('sites', 'err', String(err));
    } finally {
      runtimeBusy = false;
    }
  }

  async function setSiteNodeVersion(version: string) {
    if (!selected) return;
    runtimeBusy = true;
    try {
      await servicesApi.setSiteNodeVersion(selected.domain, version);
      deps.onLog(
        'sites',
        'ok',
        version ? `Pinned Node v${version} for ${selected.domain}` : `Reset Node version for ${selected.domain}`,
      );
      deps.onRefresh();
    } catch (err) {
      setStatus(String(err), true);
      deps.onLog('sites', 'err', String(err));
    } finally {
      runtimeBusy = false;
    }
  }

  function refreshMetaAndSites() {
    invalidateCache('meta:editors');
    invalidateCache('meta:phpVersions');
    invalidateCache('meta:nodeVersions');
    deps.onRefresh();
    void loadMeta(true);
    void loadWorktreeStacks();
    if (selected) void loadSiteExtras(selected);
  }

  return {
    get selected() {
      return selected;
    },
    get editorMode() {
      return editorMode;
    },
    get activeTab() {
      return activeTab;
    },
    get siteQuery() {
      return siteQuery;
    },
    set siteQuery(v: string) {
      siteQuery = v;
    },
    get gitBranches() {
      return gitBranches;
    },
    get targetBranch() {
      return targetBranch;
    },
    set targetBranch(v: string) {
      targetBranch = v;
    },
    get worktreeName() {
      return worktreeName;
    },
    set worktreeName(v: string) {
      worktreeName = v;
    },
    get editorText() {
      return editorText;
    },
    set editorText(v: string) {
      editorText = v;
    },
    get envLoading() {
      return envLoading;
    },
    get envLoadError() {
      return envLoadError;
    },
    get envDirty() {
      return envDirty;
    },
    get statusMsg() {
      return statusMsg;
    },
    get statusError() {
      return statusError;
    },
    get watcherName() {
      return watcherName;
    },
    set watcherName(v: string) {
      watcherName = v;
    },
    get watcherCmd() {
      return watcherCmd;
    },
    set watcherCmd(v: string) {
      watcherCmd = v;
    },
    get shareProvider() {
      return shareProvider;
    },
    set shareProvider(v: string) {
      shareProvider = v;
      shareError = '';
    },
    get shareProviders() {
      return shareProviders;
    },
    get shareProviderStatuses() {
      return shareProviderStatuses;
    },
    get shareStarting() {
      return shareStarting;
    },
    get shareError() {
      return shareError;
    },
    get tunnelAuthOpen() {
      return tunnelAuthOpen;
    },
    set tunnelAuthOpen(v: boolean) {
      tunnelAuthOpen = v;
    },
    get editors() {
      return editors;
    },
    get foundEditors() {
      return foundEditors;
    },
    get phpVersions() {
      return phpVersions;
    },
    get nodeVersions() {
      return nodeVersions;
    },
    get dnsStatus() {
      return dnsStatus;
    },
    get siteAliases() {
      return siteAliases;
    },
    get aliasesOpen() {
      return aliasesOpen;
    },
    set aliasesOpen(v: boolean) {
      aliasesOpen = v;
    },
    get aliasesBusy() {
      return aliasesBusy;
    },
    get runtimeBusy() {
      return runtimeBusy;
    },
    get siteNodeVersion() {
      return siteNodeVersion;
    },
    get siteTasks() {
      return siteTasks;
    },
    get tasksLoading() {
      return tasksLoading;
    },
    get pickedEditorId() {
      return pickedEditorId;
    },
    set pickedEditorId(v: string) {
      pickedEditorId = v;
    },
    get pendingDiscard() {
      return pendingDiscard;
    },
    set pendingDiscard(v: PendingDiscardState | null) {
      pendingDiscard = v;
    },
    get worktreeStacks() {
      return worktreeStacks;
    },
    get worktreeStacksLoading() {
      return worktreeStacksLoading;
    },
    get worktreeFilter() {
      return worktreeFilter;
    },
    set worktreeFilter(v: 'all' | 'worktrees') {
      worktreeFilter = v;
    },
    get worktreeDialogOpen() {
      return worktreeDialogOpen;
    },
    set worktreeDialogOpen(v: boolean) {
      worktreeDialogOpen = v;
    },
    loadWorktreeStacks,
    syncWithSites,
    loadMeta,
    requestSelectSite,
    requestMode,
    handleTabChange,
    syncAllVhosts,
    saveEnv,
    runGitAction,
    trustLocalCA,
    syncHostsElevated,
    copySiteUrl,
    openSelectedSite,
    enableTLS,
    openEditor,
    openShell,
    startWatcher,
    startShare,
    startShareWithOpts,
    openTunnelAuth,
    removeManualSite,
    runQuickTask,
    saveSiteAliases,
    setSitePHPVersion,
    setSiteNodeVersion,
    refreshMetaAndSites,
  };
}
