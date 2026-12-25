<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import { UiDropdownMenu, UiSplitPane, UiStatusDot, UiToolbar, type UiMenuItem } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { sitesApi } from '../modules/sites/api';
  import type { ShareTunnelInfo, Site, WatcherStatus } from '../lib/types';
  import QuickAppModal from './sites/QuickAppModal.svelte';
  import RegisterSiteModal from './sites/RegisterSiteModal.svelte';
  import SiteInspectorPane from './sites/SiteInspectorPane.svelte';
  import SitesSidebar from './sites/SitesSidebar.svelte';
  import SiteWorktreeDialog from './sites/SiteWorktreeDialog.svelte';
  import TunnelAuthModal from './sites/TunnelAuthModal.svelte';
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
  <UiToolbar title="Sites">
    {#snippet meta()}
      <span class="meta-item mono">{sites.length} site{sites.length === 1 ? '' : 's'}</span>
      <span class="meta-item mono">.{tld}</span>
      <span class="meta-item">
        <UiStatusDot
          tone={st.dnsStatus.running ? 'ok' : 'idle'}
          label={st.dnsStatus.running ? `DNS :${st.dnsStatus.port}` : 'DNS off'}
          title={st.dnsStatus.running
            ? `Loopback DNS active on ${st.dnsStatus.listenAddr} (*.${st.dnsStatus.tld})`
            : 'Loopback DNS inactive (configure in Settings)'}
          mono={true}
        />
      </span>
    {/snippet}

    {#snippet actions()}
      <button class="btn btn-sm" type="button" onclick={() => void st.syncAllVhosts()}>Sync vhosts</button>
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

<RegisterSiteModal open={regOpen} {tld} {wwwRoot} onClose={() => (regOpen = false)} {onRefresh} {onLog} />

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
  phpVersions={st.phpVersions}
  foundEditors={st.foundEditors}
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

<SiteWorktreeDialog
  open={st.worktreeDialogOpen}
  site={st.selected}
  gitBranches={st.gitBranches}
  onClose={() => (st.worktreeDialogOpen = false)}
  onProvisioned={() => {
    void st.loadWorktreeStacks();
    onRefresh();
  }}
  {onLog}
/>

<TunnelAuthModal
  open={st.tunnelAuthOpen}
  providers={st.shareProviders}
  initialProvider={st.shareProvider}
  siteDomain={st.selected?.domain ?? ''}
  onClose={() => (st.tunnelAuthOpen = false)}
  onHasToken={(provider) => sitesApi.hasTunnelToken(provider)}
  onSaveToken={(provider, token) => sitesApi.setTunnelToken(provider, token)}
  onDeleteToken={(provider) => sitesApi.deleteTunnelToken(provider)}
  onStartTunnel={st.selected ? st.startShareWithOpts : undefined}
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
    if (tgt) void st.runQuickTask('artisan migrate', 'php artisan migrate', tgt);
  }}
/>

<ConfirmModal
  open={st.pendingDiscard !== null}
  title={st.pendingDiscard?.title ?? 'Discard unsaved changes?'}
  message={st.pendingDiscard?.message ?? ''}
  confirmLabel={st.pendingDiscard?.confirmLabel ?? 'Discard'}
  danger={true}
  onCancel={() => (st.pendingDiscard = null)}
  onConfirm={() => {
    const next = st.pendingDiscard;
    st.pendingDiscard = null;
    next?.run();
  }}
/>

<style>
  .meta-item {
    display: inline-flex;
    align-items: center;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
</style>
