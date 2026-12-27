<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { UiSplitPane, type UiMenuItem } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { sitesApi } from '../modules/sites/api';
  import type { ShareTunnelInfo, Site, WatcherStatus } from '../lib/types';
  import SiteInspectorPane from './sites/SiteInspectorPane.svelte';
  import SitesModals from './sites/SitesModals.svelte';
  import SitesSidebar from './sites/SitesSidebar.svelte';
  import SitesToolbar from './sites/SitesToolbar.svelte';
  import { createSitesState } from './sites/sitesState.svelte';
  import {
    buildInspectorTabs,
    buildSiteMenuItems,
    filterSitesList,
    getEditorAriaLabel,
    getEditorLang,
    isEditableTarget,
    summarizeWorktreeStacks,
    watcherMatchesSite,
  } from './sites/sitesViewHelpers';

  interface Props {
    sites: Site[];
    watchers: WatcherStatus[];
    shareTunnels: ShareTunnelInfo[];
    defaultEditor?: string;
    tld?: string;
    wwwRoot?: string;
    siteNodeVersions?: Record<string, string>;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
    onOpenPaths: () => void;
    onJumpTerminal?: (path: string) => void;
    onJumpHttp?: (url: string) => void;
    onJumpLogs?: () => void;
  }

  let {
    sites,
    watchers,
    shareTunnels,
    defaultEditor = '',
    tld = 'test',
    wwwRoot = '',
    siteNodeVersions = {},
    onRefresh,
    onLog,
    onOpenPaths,
    onJumpTerminal,
    onJumpHttp,
    onJumpLogs,
  }: Props = $props();

  const st = createSitesState({
    getDefaultEditor: () => defaultEditor,
    onRefresh: () => onRefresh(),
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  let quickOpen = $state(false);
  let regOpen = $state(false);
  let qaName = $state('');
  let qaTemplate = $state('php');
  let qaPHP = $state('');
  let qaEditor = $state('');
  let qaCreateDB = $state(false);
  let qaDBEngine = $state('sqlite');
  let qaTLS = $state(true);
  let qaBusy = $state(false);
  let confirmMigrateSite = $state<Site | null>(null);
  let searchInputEl = $state<HTMLInputElement | null>(null);

  const isReadOnly = $derived(st.editorMode !== 'env' || st.envLoading || Boolean(st.envLoadError));
  const isEditorTab = $derived(st.activeTab !== 'watchers' && st.activeTab !== 'worktrees' && st.activeTab !== 'share');
  const worktreeSummary = $derived(summarizeWorktreeStacks(st.worktreeStacks));
  const worktreeDomainSet = $derived(worktreeSummary.domains);
  const worktreeCountByParent = $derived(worktreeSummary.countByParent);
  const selectedWorktreeCount = $derived(
    st.selected ? (worktreeCountByParent.get(st.selected.domain.toLowerCase()) ?? 0) : 0,
  );
  const selectedWatchers = $derived(st.selected ? watchers.filter((w) => watcherMatchesSite(w, st.selected!)) : []);
  const selectedShareTunnels = $derived(st.selected ? shareTunnels.filter((t) => t.site === st.selected?.domain) : []);
  const resolvedEditor = $derived.by(() => {
    const want = st.pickedEditorId || st.selected?.manifest?.editor || defaultEditor;
    return st.foundEditors.find((e) => e.id === want) ?? st.foundEditors[0] ?? null;
  });
  const filteredSites = $derived(filterSitesList(sites, st.siteQuery, st.worktreeFilter, worktreeDomainSet));
  const inspectorTabs = $derived(
    buildInspectorTabs(st.selected, selectedWatchers.length, selectedShareTunnels.length, selectedWorktreeCount),
  );
  const editorAriaLabel = $derived(getEditorAriaLabel(st.editorMode, st.selected));
  const editorLang = $derived(getEditorLang(st.editorMode));

  const toolbarMenuItems = $derived<UiMenuItem[]>([
    { id: 'register', label: 'Register site', icon: 'plus', onSelect: () => (regOpen = true) },
    { id: 'refresh', label: 'Refresh', icon: 'refresh', onSelect: () => st.refreshMetaAndSites() },
    { kind: 'separator', id: 'sep-sys' },
    {
      id: 'trust-ca',
      label: 'Trust Root CA',
      icon: 'shield',
      onSelect: () => void st.trustLocalCA(),
    },
    { id: 'preview-hosts', label: 'Preview hosts', icon: 'doc', onSelect: () => st.requestMode('hosts') },
    {
      id: 'sync-hosts',
      label: 'Sync hosts',
      icon: 'lock',
      onSelect: () => void st.syncHostsElevated(),
    },
  ]);

  function siteMenuItems(site: Site): UiMenuItem[] {
    return buildSiteMenuItems(site, {
      onOpenShell: () => void st.openShell(),
      onOpenExplorer: (s) => void coreApi.openAbsoluteDir(s.path).catch((e) => onLog('sites', 'err', String(e))),
      onJumpHttp,
      onJumpLogs,
      onToggleAliases: (s) => {
        if (st.selected?.domain !== s.domain) st.requestSelectSite(s);
        st.aliasesOpen = !st.aliasesOpen;
      },
      onCopyUrl: (s) => void st.copySiteUrl(s),
      onEnableTLS: (s) => void st.enableTLS(s),
      onRemoveManualSite: (s) => void st.removeManualSite(s),
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (
      quickOpen ||
      regOpen ||
      st.worktreeDialogOpen ||
      st.tunnelAuthOpen ||
      confirmMigrateSite !== null ||
      st.pendingDiscard !== null
    )
      return;
    if (isEditableTarget(e.target)) return;

    if (e.key === '/') {
      e.preventDefault();
      searchInputEl?.focus();
      searchInputEl?.select();
      return;
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (filteredSites.length === 0) return;
      e.preventDefault();
      const idx = filteredSites.findIndex((s) => s.domain === st.selected?.domain);
      const nextIdx =
        e.key === 'ArrowDown' ? (idx < 0 ? 0 : Math.min(filteredSites.length - 1, idx + 1)) : idx <= 0 ? 0 : idx - 1;
      const target = filteredSites[nextIdx];
      if (target) st.requestSelectSite(target);
      return;
    }
    if (e.key === 'o' && st.selected) {
      e.preventDefault();
      st.openSelectedSite();
      return;
    }
    if (e.key === 'e' && st.selected) {
      e.preventDefault();
      void st.openEditor();
    }
  }

  function openQuickApp() {
    if (st.editors.length === 0 || st.phpVersions.length === 0) void st.loadMeta(false);
    quickOpen = true;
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

  $effect(() => {
    const currentSites = sites;
    untrack(() => st.syncWithSites(currentSites));
  });

  onMount(() => {
    void st.loadMeta(false);
    void st.loadWorktreeStacks();
  });
</script>

<svelte:window onkeydown={handleKeydown} />

<div class="workbench">
  <SitesToolbar
    sitesCount={sites.length}
    {tld}
    dnsStatus={st.dnsStatus}
    {toolbarMenuItems}
    onSyncAllVhosts={() => void st.syncAllVhosts()}
    onOpenQuickApp={openQuickApp}
  />

  <UiSplitPane storageKey="sitesSplit" defaultSize={270} minFirst={200} maxFirst={420} ariaLabel="Resize sites list">
    {#snippet first()}
      <SitesSidebar
        {sites}
        {filteredSites}
        selected={st.selected}
        siteQuery={st.siteQuery}
        phpVersions={st.phpVersions}
        worktreeFilter={st.worktreeFilter}
        {worktreeDomainSet}
        {worktreeCountByParent}
        bind:searchInputEl
        onQueryChange={(v) => (st.siteQuery = v)}
        onWorktreeFilterChange={(v) => (st.worktreeFilter = v)}
        onSelectSite={st.requestSelectSite}
        onOpenQuickApp={openQuickApp}
        {onOpenPaths}
        {siteMenuItems}
      />
    {/snippet}

    {#snippet second()}
      <SiteInspectorPane
        selected={st.selected}
        activeTab={st.activeTab}
        editorMode={st.editorMode}
        bind:editorText={st.editorText}
        {editorLang}
        {editorAriaLabel}
        {isReadOnly}
        {isEditorTab}
        envDirty={st.envDirty}
        envLoading={st.envLoading}
        envLoadError={st.envLoadError}
        statusMsg={st.statusMsg}
        statusError={st.statusError}
        {inspectorTabs}
        foundEditors={st.foundEditors}
        {resolvedEditor}
        pickedEditorId={st.pickedEditorId}
        siteMeta={{
          phpVersions: st.phpVersions,
          nodeVersions: st.nodeVersions,
          siteNodeVersion: st.siteNodeVersion,
          configuredNodeVersion: st.selected ? (siteNodeVersions[st.selected.domain] ?? '') : '',
          aliases: st.siteAliases,
          aliasesOpen: st.aliasesOpen,
          aliasesBusy: st.aliasesBusy,
          runtimeBusy: st.runtimeBusy,
          onToggleAliases: () => (st.aliasesOpen = !st.aliasesOpen),
          onSaveAliases: (next) => st.saveSiteAliases(next),
          onSetPHPVersion: (ver) => void st.setSitePHPVersion(ver),
          onSetNodeVersion: (ver) => void st.setSiteNodeVersion(ver),
        }}
        siteTasks={st.siteTasks}
        tasksLoading={st.tasksLoading}
        {selectedWatchers}
        {selectedShareTunnels}
        worktreeStacks={st.worktreeStacks}
        worktreeStacksLoading={st.worktreeStacksLoading}
        watcherName={st.watcherName}
        watcherCmd={st.watcherCmd}
        gitBranches={st.gitBranches}
        targetBranch={st.targetBranch}
        worktreeName={st.worktreeName}
        shareProvider={st.shareProvider}
        shareProviderStatuses={st.shareProviderStatuses}
        shareStarting={st.shareStarting}
        shareError={st.shareError}
        {siteMenuItems}
        onOpenSelectedSite={st.openSelectedSite}
        onOpenShell={() => void st.openShell()}
        onOpenEditor={(id) => void st.openEditor(id)}
        onPickedEditorChange={(id) => (st.pickedEditorId = id)}
        onTabChange={st.handleTabChange}
        onSaveEnv={() => void st.saveEnv()}
        onOpenTunnelAuth={() => void st.openTunnelAuth()}
        onWatcherNameChange={(v) => (st.watcherName = v)}
        onWatcherCmdChange={(v) => (st.watcherCmd = v)}
        onStartWatcher={() => void st.startWatcher()}
        onTargetBranchChange={(v) => (st.targetBranch = v)}
        onWorktreeNameChange={(v) => (st.worktreeName = v)}
        onShareProviderChange={(v) => (st.shareProvider = v)}
        onStartShare={() => void st.startShare()}
        onRunQuickTask={(label, cmd, target) => void st.runQuickTask(label, cmd, target)}
        onConfirmMigrate={(target) => (confirmMigrateSite = target)}
        onRunGitAction={st.runGitAction}
        onOpenWorktreeDialog={() => (st.worktreeDialogOpen = true)}
        onRefreshWorktrees={() => void st.loadWorktreeStacks()}
        {onJumpTerminal}
        {onRefresh}
        {onLog}
      />
    {/snippet}
  </UiSplitPane>
</div>

<SitesModals
  {regOpen}
  {quickOpen}
  worktreeDialogOpen={st.worktreeDialogOpen}
  tunnelAuthOpen={st.tunnelAuthOpen}
  selected={st.selected}
  {tld}
  {wwwRoot}
  {qaName}
  {qaTemplate}
  {qaPHP}
  {qaEditor}
  {qaTLS}
  {qaCreateDB}
  {qaDBEngine}
  {qaBusy}
  phpVersions={st.phpVersions}
  foundEditors={st.foundEditors}
  gitBranches={st.gitBranches}
  shareProviders={st.shareProviders}
  shareProvider={st.shareProvider}
  {confirmMigrateSite}
  pendingDiscard={st.pendingDiscard}
  onCloseReg={() => (regOpen = false)}
  onCloseQuick={() => {
    if (!qaBusy) quickOpen = false;
  }}
  onSubmitQuick={submitQuickApp}
  onQaNameChange={(v) => (qaName = v)}
  onQaTemplateChange={(v) => (qaTemplate = v)}
  onQaPHPChange={(v) => (qaPHP = v)}
  onQaEditorChange={(v) => (qaEditor = v)}
  onQaTLSChange={(v) => (qaTLS = v)}
  onQaCreateDBChange={(v) => (qaCreateDB = v)}
  onQaDBEngineChange={(v) => (qaDBEngine = v)}
  onCloseWorktree={() => (st.worktreeDialogOpen = false)}
  onWorktreeProvisioned={() => {
    void st.loadWorktreeStacks();
    onRefresh();
  }}
  onCloseTunnelAuth={() => (st.tunnelAuthOpen = false)}
  onStartTunnel={st.selected ? st.startShareWithOpts : undefined}
  onCancelMigrate={() => (confirmMigrateSite = null)}
  onConfirmMigrate={(tgt) => {
    confirmMigrateSite = null;
    void st.runQuickTask('artisan migrate', 'php artisan migrate', tgt);
  }}
  onCancelDiscard={() => (st.pendingDiscard = null)}
  onConfirmDiscard={(next) => {
    st.pendingDiscard = null;
    next.run();
  }}
  {onRefresh}
  {onLog}
/>
