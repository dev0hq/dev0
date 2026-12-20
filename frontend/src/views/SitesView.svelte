<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import {
    UiCodeEditor,
    UiDialog,
    UiDropdownMenu,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type CodeEditorLang,
    type UiMenuItem,
    type UiTabItem,
  } from '../components/ui';
  import GitWriteControls from './sites/GitWriteControls.svelte';
  import QuickAppModal from './sites/QuickAppModal.svelte';
  import SiteWatchersPanel from './sites/SiteWatchersPanel.svelte';
  import TunnelAuthModal, { type TunnelStartPayload } from './sites/TunnelAuthModal.svelte';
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
  type InspectorTab = EditorMode | 'watchers' | 'share';

  const runtimeOptions = [
    { value: 'php', label: 'php' },
    { value: 'proxy', label: 'proxy' },
    { value: 'static', label: 'static' },
  ];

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
  let tunnelAuthOpen = $state(false);

  function resolveSitePHPPort(site: Site): number {
    if (site.runtime !== 'php' || phpVersions.length === 0) return 0;
    const pinned = site.manifest?.phpVersion?.trim() ?? '';
    if (pinned) {
      const exact = phpVersions.find((v) => v.version === pinned || v.version.startsWith(pinned));
      if (exact && exact.port > 0) return exact.port;
    }
    return phpVersions[0]?.port ?? 0;
  }

  let editors = $state.raw<EditorInfo[]>([]);
  let phpVersions = $state.raw<PHPVersion[]>([]);
  let pickedEditorId = $state('');
  let editorSeq = 0;
  let branchesSeq = 0;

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
  const isEditorTab = $derived(activeTab !== 'watchers' && activeTab !== 'share');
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

  const inspectorTabs = $derived.by<UiTabItem[]>(() => {
    const items: UiTabItem[] = [{ id: 'env', label: '.env' }];
    if (selected?.git.isRepo) {
      items.push({ id: 'gitdiff', label: 'Diff' });
    }
    items.push(
      { id: 'vhost', label: 'Vhost' },
      { id: 'manifest', label: '.dev0.json' },
      { id: 'hosts', label: 'Hosts' },
      {
        id: 'watchers',
        label: 'Watchers & Git',
        count: selectedWatchers.length > 0 ? selectedWatchers.length : undefined,
      },
      {
        id: 'share',
        label: 'Share',
        count: selectedShareTunnels.length > 0 ? selectedShareTunnels.length : undefined,
      },
    );
    return items;
  });

  const toolbarMenuItems = $derived<UiMenuItem[]>([
    {
      id: 'register',
      label: 'Register site',
      icon: 'plus',
      onSelect: () => (regOpen = true),
    },
    {
      id: 'refresh',
      label: 'Refresh',
      icon: 'refresh',
      onSelect: () => {
        invalidateCache('meta:editors');
        invalidateCache('meta:phpVersions');
        onRefresh();
        void loadMeta(true);
      },
    },
    { kind: 'separator', id: 'sep-sys' },
    {
      id: 'trust-ca',
      label: 'Trust Root CA',
      icon: 'shield',
      onSelect: () => {
        void sitesApi
          .trustLocalCA()
          .then(() => onLog('tls', 'ok', 'Root CA trusted'))
          .catch((e) => onLog('tls', 'err', String(e)));
      },
    },
    {
      id: 'preview-hosts',
      label: 'Preview hosts',
      icon: 'doc',
      onSelect: () => requestMode('hosts'),
    },
    {
      id: 'sync-hosts',
      label: 'Sync hosts',
      icon: 'lock',
      onSelect: () => {
        void sitesApi
          .syncHostsElevated()
          .then(() => onLog('hosts', 'ok', 'Synced Windows hosts file'))
          .catch((e) => onLog('hosts', 'err', String(e)));
      },
    },
  ]);

  const editorAriaLabel = $derived.by(() => {
    if (editorMode === 'hosts') return 'Windows hosts block preview (read-only)';
    if (editorMode === 'gitdiff') return `Git diff for ${selected?.name ?? 'site'} (read-only)`;
    if (editorMode === 'vhost') return `Nginx vhost for ${selected?.domain ?? 'site'} (read-only)`;
    if (editorMode === 'manifest') return `.dev0.json manifest for ${selected?.name ?? 'site'} (read-only)`;
    return `.env file for ${selected?.domain ?? 'site'}`;
  });

  const editorLang = $derived.by<CodeEditorLang>(() => {
    if (editorMode === 'env') return 'env';
    if (editorMode === 'gitdiff') return 'diff';
    if (editorMode === 'manifest') return 'json';
    if (editorMode === 'vhost' || editorMode === 'hosts') return 'conf';
    return 'text';
  });

  function siteMenuItems(site: Site): UiMenuItem[] {
    const items: UiMenuItem[] = [
      {
        id: 'copy-url',
        label: 'Copy URL',
        icon: 'copy',
        onSelect: () => void copySiteUrl(site),
      },
      {
        id: 'tls',
        label: site.tlsEnabled ? 'Renew TLS' : 'Enable TLS',
        icon: 'lock',
        onSelect: () => void enableTLS(site),
      },
    ];
    if (site.manual) {
      items.push(
        { kind: 'separator', id: 'sep-rm' },
        {
          id: 'unregister',
          label: 'Unregister',
          icon: 'trash',
          danger: true,
          onSelect: () => void removeManualSite(site),
        },
      );
    }
    return items;
  }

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
    if (mode === editorMode && mode !== 'hosts' && activeTab === mode) return;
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

  function handleTabChange(next: string) {
    const tab = next as InspectorTab;
    if (tab === 'watchers' || tab === 'share') {
      activeTab = tab;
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
    activeTab = 'gitdiff';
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
    activeTab = 'hosts';
    envLoading = false;
    envLoadError = '';
    try {
      const text = await sitesApi.previewHostsBlock();
      if (seq !== editorSeq) return;
      editorText = text;
      setStatus('Read-only preview of managed # BEGIN DEV0 block. Use ⋯ → Sync hosts to apply.', false);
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
    activeTab = 'vhost';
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
    activeTab = 'manifest';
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

  async function startShareWithOpts(payload: TunnelStartPayload) {
    if (!selected) return;
    const localUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`;
    await sitesApi.startShareWithOptions({
      site: selected.domain,
      provider: payload.provider,
      localUrl,
      subdomain: payload.subdomain || undefined,
      domain: payload.domain || undefined,
    });
    onLog('share', 'ok', `Started ${payload.provider} tunnel for ${selected.domain}`);
    onRefresh();
  }

  async function openTunnelAuth() {
    try {
      const list = await sitesApi.listShareProviders();
      if (list.length > 0) shareProviders = list;
    } catch {
      // keep default provider list
    }
    tunnelAuthOpen = true;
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

<div class="workbench">
  <UiToolbar title="Sites">
    {#snippet meta()}
      <span class="meta-item mono">{sites.length}</span>
      <span class="meta-item">site{sites.length === 1 ? '' : 's'}</span>
      <span class="meta-sep" aria-hidden="true">·</span>
      <span class="meta-item mono">.{tld}</span>
    {/snippet}

    {#snippet actions()}
      <button class="btn btn-sm" type="button" onclick={syncAllVhosts}>Sync vhosts</button>
      <button class="btn btn-sm btn-primary" type="button" onclick={openQuickApp}>
        <Icon name="plus" size={13} />
        <span>Quick App</span>
      </button>
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        triggerIconSize={15}
        align="end"
        ariaLabel="More site actions"
        items={toolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  <UiSplitPane storageKey="sitesSplit" defaultSize={270} minFirst={200} maxFirst={420} ariaLabel="Resize sites list">
    {#snippet first()}
      <aside class="wb-sidebar sites-sidebar">
        <div class="wb-sidebar-head">
          <div class="search-wrap">
            <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
            <input
              class="ui-input site-search"
              type="search"
              aria-label="Filter sites"
              placeholder="Filter sites…"
              bind:value={siteQuery}
            />
          </div>
          {#if siteQuery}
            <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => (siteQuery = '')}>
              <Icon name="close" size={12} />
            </button>
          {/if}
        </div>

        <div class="wb-sidebar-list">
          {#if sites.length === 0}
            <UiEmptyState
              icon="globe"
              title="No sites found"
              description="Add a project folder in Settings or create a Quick App."
            >
              {#snippet action()}
                <div class="row-wrap">
                  <button class="btn btn-sm btn-primary" type="button" onclick={openQuickApp}>Quick App</button>
                  <button class="btn btn-sm" type="button" onclick={onOpenPaths}>Settings</button>
                </div>
              {/snippet}
            </UiEmptyState>
          {:else if filteredSites.length === 0}
            <UiEmptyState icon="search" title="No matching sites" description="No sites match “{siteQuery}”.">
              {#snippet action()}
                <button class="btn btn-sm" type="button" onclick={() => (siteQuery = '')}>Clear filter</button>
              {/snippet}
            </UiEmptyState>
          {:else}
            {#each filteredSites as site (site.domain)}
              {@const phpPort = resolveSitePHPPort(site)}
              <div class="list-row site-row" class:sel-row={selected?.domain === site.domain}>
                <button
                  class="list-row-main site-pick-btn"
                  type="button"
                  aria-pressed={selected?.domain === site.domain}
                  onclick={() => requestSelectSite(site)}
                >
                  <span class="list-row-title mono">{site.domain}</span>
                  <span class="site-meta-line">
                    <span class="mono site-runtime">
                      {site.runtime}{site.manifest?.phpVersion ? ` ${site.manifest.phpVersion}` : ''}{site.proxyPort
                        ? ` :${site.proxyPort}`
                        : phpPort > 0
                          ? ` :${phpPort}`
                          : ''}
                    </span>
                    <UiStatusDot
                      tone={site.tlsEnabled ? 'ok' : 'idle'}
                      title={site.tlsEnabled ? 'HTTPS enabled' : 'HTTP only'}
                    />
                    {#if site.git.isRepo}
                      <span class="site-git-dot" title="{site.git.branch} ({site.git.summary})">
                        <UiStatusDot tone={site.git.dirty > 0 ? 'warn' : 'ok'} />
                        <span class="mono truncate">{site.git.branch}</span>
                      </span>
                    {/if}
                  </span>
                </button>
                <div class="row-hover-actions">
                  <UiDropdownMenu
                    triggerClass="btn-icon sm"
                    triggerIcon="more-horizontal"
                    triggerIconSize={13}
                    align="end"
                    ariaLabel="Actions for {site.domain}"
                    items={siteMenuItems(site)}
                  />
                </div>
              </div>
            {/each}
          {/if}
        </div>
      </aside>
    {/snippet}

    {#snippet second()}
      <section class="wb-pane flex-1">
        {#if !selected}
          <UiEmptyState
            icon="globe"
            title="Select a site"
            description="Choose a site from the list to inspect files, watchers, and share tunnels."
            centered={true}
          />
        {:else}
          {@const siteUrl = `${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`}
          <div class="site-head">
            <div class="site-head-left min-w-0">
              <strong class="mono truncate site-domain" title={selected.path}>{selected.domain}</strong>
              <UiStatusDot
                tone={selected.tlsEnabled ? 'ok' : 'idle'}
                title={selected.tlsEnabled ? 'HTTPS enabled' : 'HTTP only'}
              />
              {#if selected.git.isRepo}
                <UiStatusDot
                  tone={selected.git.dirty > 0 ? 'warn' : 'ok'}
                  label={selected.git.branch}
                  title="{selected.git.branch} ({selected.git.summary})"
                  mono={true}
                />
              {/if}
            </div>

            <div class="site-head-actions">
              <button
                class="btn-icon"
                type="button"
                title="Open in browser ({siteUrl})"
                aria-label="Open {siteUrl} in browser"
                onclick={openSelectedSite}
              >
                <Icon name="external" size={14} />
              </button>
              <button
                class="btn-icon"
                type="button"
                title="Open folder in Explorer"
                aria-label="Open folder in Explorer"
                onclick={() => {
                  if (selected) {
                    void coreApi.openAbsoluteDir(selected.path).catch((e) => onLog('sites', 'err', String(e)));
                  }
                }}
              >
                <Icon name="folder" size={14} />
              </button>
              <button
                class="btn-icon"
                type="button"
                title="Open Stack Shell"
                aria-label="Open Stack Shell"
                onclick={openShell}
              >
                <Icon name="terminal" size={14} />
              </button>
              {#if onJumpTerminal}
                <button
                  class="btn-icon"
                  type="button"
                  title="Open Terminal at {selected.path}"
                  aria-label="Open Terminal at {selected.path}"
                  onclick={() => selected && onJumpTerminal(selected.path)}
                >
                  <Icon name="terminal-square" size={14} />
                </button>
              {/if}
              {#if onJumpHttp}
                <button
                  class="btn-icon"
                  type="button"
                  title="Open HTTP tester with {siteUrl}"
                  aria-label="Open HTTP tester with {siteUrl}"
                  onclick={() => onJumpHttp(siteUrl)}
                >
                  <Icon name="http" size={14} />
                </button>
              {/if}
              {#if onJumpLogs}
                <button class="btn-icon" type="button" title="Open Logs" aria-label="Open Logs" onclick={onJumpLogs}>
                  <Icon name="logs" size={14} />
                </button>
              {/if}

              <span class="head-sep" aria-hidden="true"></span>

              <div class="ed-split">
                <button class="btn btn-sm" type="button" onclick={() => openEditor()}>
                  <Icon name="code" size={13} />
                  <span>{resolvedEditor?.name ?? 'Editor'}</span>
                </button>
                {#if foundEditors.length > 1}
                  <UiSelect
                    compact={true}
                    align="end"
                    maxWidth="120px"
                    ariaLabel="Choose editor"
                    value={pickedEditorId || resolvedEditor?.id || ''}
                    items={foundEditors.map((ed) => ({ value: ed.id, label: ed.name }))}
                    onValueChange={(next) => {
                      pickedEditorId = next;
                      void openEditor(next);
                    }}
                  />
                {/if}
              </div>

              <UiDropdownMenu
                triggerClass="btn-icon"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                align="end"
                ariaLabel="Actions for {selected.domain}"
                items={siteMenuItems(selected)}
              />
            </div>
          </div>

          <div class="site-tabs-bar">
            <UiTabs
              variant="underline"
              size="sm"
              ariaLabel="Site inspector"
              items={inspectorTabs}
              value={activeTab}
              onValueChange={handleTabChange}
            />
            <div class="tabs-actions">
              {#if isEditorTab}
                {#if activeTab === 'env'}
                  {#if envDirty}
                    <UiStatusDot tone="warn" label="Unsaved" />
                  {/if}
                  <button
                    class="btn btn-sm"
                    class:btn-primary={envDirty}
                    type="button"
                    disabled={envLoading || Boolean(envLoadError)}
                    onclick={saveEnv}
                  >
                    Save .env
                  </button>
                {:else}
                  <span class="mono muted ro-label">Read-only</span>
                {/if}
              {:else if activeTab === 'share'}
                <button class="btn btn-sm" type="button" onclick={openTunnelAuth}>
                  <Icon name="lock" size={12} />
                  <span>Tunnel auth</span>
                </button>
              {/if}
            </div>
          </div>

          <div class="wb-body">
            {#if activeTab === 'watchers' || activeTab === 'share'}
              <div class="wb-scroll">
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
                  section={activeTab === 'share' ? 'share' : 'watchers'}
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
                {#if activeTab === 'watchers' && selected.git.isRepo}
                  <div class="git-write-wrap">
                    <GitWriteControls
                      repoPath={selected.path}
                      currentBranch={selected.git.branch}
                      branches={gitBranches}
                      onStageFiles={(repo, paths) => sitesApi.gitStageFiles(repo, paths)}
                      onUnstageFiles={(repo, paths) => sitesApi.gitUnstageFiles(repo, paths)}
                      onCommit={async (repo, msg) => {
                        const hash = await sitesApi.gitCommit(repo, msg);
                        onRefresh();
                        return hash;
                      }}
                      onPush={async (repo, remote, branch, setUpstream) => {
                        await sitesApi.gitPush(repo, remote, branch, setUpstream);
                        onRefresh();
                      }}
                      onFetch={async (repo, remote) => {
                        await sitesApi.gitFetch(repo, remote);
                        onRefresh();
                      }}
                      onDeleteBranch={async (repo, branch, force) => {
                        await sitesApi.gitDeleteBranch(repo, branch, force);
                        onRefresh();
                      }}
                      onRefreshWorktrees={(repo) => sitesApi.gitListWorktrees(repo)}
                      onRemoveWorktree={async (repo, wtPath, force) => {
                        await sitesApi.gitRemoveWorktree(repo, wtPath, force);
                        onRefresh();
                      }}
                      {onLog}
                    />
                  </div>
                {/if}
              </div>
            {:else}
              <UiCodeEditor
                ariaLabel={editorAriaLabel}
                lang={editorLang}
                readOnly={isReadOnly}
                lineNumbers={true}
                bind:value={editorText}
                onSave={() => {
                  if (editorMode === 'env' && !envLoading && !envLoadError && selected) {
                    void saveEnv();
                  }
                }}
              />
              <div class="status-note mono truncate" class:is-error={statusError} role="status" title={statusMsg}>
                {statusMsg}
              </div>
            {/if}
          </div>
        {/if}
      </section>
    {/snippet}
  </UiSplitPane>
</div>

<UiDialog
  open={regOpen}
  onClose={() => {
    if (!regBusy) regOpen = false;
  }}
  title="Register site"
  width="480px"
  dismissible={!regBusy}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitRegisterSite();
    }}
  >
    <UiFormField label="Domain" forId="reg-domain" required={true}>
      <input id="reg-domain" class="ui-input mono w-full" type="text" placeholder="app.{tld}" bind:value={regDomain} />
    </UiFormField>

    <UiFormField label="Folder path" forId="reg-path" required={true}>
      <div class="row-gap">
        <input
          id="reg-path"
          class="ui-input mono flex-1"
          type="text"
          placeholder="C:\Projects\my-app"
          bind:value={regPath}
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
      </div>
    </UiFormField>

    <div class="form-grid-2">
      <UiFormField label="Runtime" forId="reg-runtime">
        <UiSelect
          id="reg-runtime"
          items={runtimeOptions}
          value={regRuntime}
          fullWidth={true}
          mono={true}
          ariaLabel="Site runtime"
          onValueChange={(next) => (regRuntime = next)}
        />
      </UiFormField>

      {#if regRuntime === 'proxy'}
        <UiFormField label="Proxy port" forId="reg-port">
          <input id="reg-port" class="ui-input mono w-full" type="number" placeholder="3000" bind:value={regPort} />
        </UiFormField>
      {/if}
    </div>

    <label class="check-row reg-tls-row">
      <span class="check-row-title">Enable local HTTPS (TLS)</span>
      <input type="checkbox" bind:checked={regTLS} />
    </label>

    <div class="form-actions">
      <button class="btn" type="button" disabled={regBusy} onclick={() => (regOpen = false)}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={regBusy || !regDomain.trim() || !regPath.trim()}>
        {regBusy ? 'Saving…' : 'Save site'}
      </button>
    </div>
  </form>
</UiDialog>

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

<TunnelAuthModal
  open={tunnelAuthOpen}
  providers={shareProviders}
  initialProvider={shareProvider}
  siteDomain={selected?.domain ?? ''}
  onClose={() => (tunnelAuthOpen = false)}
  onHasToken={(provider) => sitesApi.hasTunnelToken(provider)}
  onSaveToken={(provider, token) => sitesApi.setTunnelToken(provider, token)}
  onDeleteToken={(provider) => sitesApi.deleteTunnelToken(provider)}
  onStartTunnel={selected ? startShareWithOpts : undefined}
  {onLog}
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
  .meta-item {
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .meta-sep {
    color: var(--border-strong);
  }
  .sites-sidebar {
    border-right: none;
    height: 100%;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 0;
  }
  .search-ico {
    position: absolute;
    left: 8px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .site-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .site-row {
    padding: 0 6px 0 0;
  }
  .site-pick-btn {
    padding: var(--list-row-pad);
    color: inherit;
    min-width: 0;
  }
  .site-meta-line {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
    color: var(--muted);
    min-width: 0;
  }
  .site-runtime {
    flex: none;
    white-space: nowrap;
  }
  .site-git-dot {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    overflow: hidden;
  }
  .site-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 44px;
    padding: 0 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    min-width: 0;
  }
  .site-head-left {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .site-domain {
    font-size: 0.9286rem;
    color: var(--text);
  }
  .site-head-actions {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex: none;
  }
  .head-sep {
    width: 1px;
    height: 16px;
    background: var(--border);
    margin: 0 6px;
    flex: none;
  }
  .ed-split {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-right: 4px;
  }
  .site-tabs-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
    min-width: 0;
  }
  .site-tabs-bar :global(.ui-tabs-list.variant-underline) {
    border-bottom: none;
  }
  .tabs-actions {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .ro-label {
    font-size: 0.7857rem;
  }
  .status-note {
    padding: 6px 14px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
    color: var(--muted);
    flex: none;
  }
  .status-note.is-error {
    color: var(--red);
  }
  .reg-tls-row {
    padding: 8px 0;
    cursor: pointer;
  }
  .git-write-wrap {
    margin-top: 12px;
  }
</style>
