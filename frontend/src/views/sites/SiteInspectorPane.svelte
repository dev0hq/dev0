<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import {
    UiCodeEditor,
    UiEmptyState,
    UiStatusDot,
    UiTabs,
    type CodeEditorLang,
    type UiMenuItem,
    type UiTabItem,
  } from '../../components/ui';
  import type {
    EditorInfo,
    ProjectTask,
    ShareProviderStatus,
    ShareTunnelInfo,
    Site,
    WatcherStatus,
  } from '../../lib/types';
  import type { WorktreeStack } from '../../modules/sites/api';
  import GitWriteControls from './GitWriteControls.svelte';
  import SiteInspectorHeader from './SiteInspectorHeader.svelte';
  import SiteMetaStrip from './SiteMetaStrip.svelte';
  import SiteWatchersPanel from './SiteWatchersPanel.svelte';
  import SiteWorktreeList from './SiteWorktreeList.svelte';
  import { createGitWriteHandlers, type EditorMode, type InspectorTab, type SiteMetaProps } from './sitesViewHelpers';

  interface Props {
    selected: Site | null;
    activeTab: InspectorTab;
    editorMode: EditorMode;
    editorText: string;
    editorLang: CodeEditorLang;
    editorAriaLabel: string;
    isReadOnly: boolean;
    isEditorTab: boolean;
    envDirty: boolean;
    envLoading: boolean;
    envLoadError: string;
    statusMsg: string;
    statusError: boolean;
    inspectorTabs: UiTabItem[];
    foundEditors: EditorInfo[];
    resolvedEditor: EditorInfo | null;
    pickedEditorId: string;
    siteMeta: SiteMetaProps;
    siteTasks: ProjectTask[];
    tasksLoading: boolean;
    selectedWatchers: WatcherStatus[];
    selectedShareTunnels: ShareTunnelInfo[];
    worktreeStacks: WorktreeStack[];
    worktreeStacksLoading?: boolean;
    watcherName: string;
    watcherCmd: string;
    gitBranches: string[];
    targetBranch: string;
    worktreeName: string;
    shareProvider: string;
    shareProviderStatuses?: ShareProviderStatus[];
    shareStarting?: boolean;
    shareError?: string;
    siteMenuItems: (site: Site) => UiMenuItem[];
    onOpenSelectedSite: () => void;
    onOpenShell: () => void;
    onOpenEditor: (id?: string) => void;
    onPickedEditorChange: (id: string) => void;
    onTabChange: (next: string) => void;
    onSaveEnv: () => void;
    onOpenTunnelAuth: () => void;
    onWatcherNameChange: (v: string) => void;
    onWatcherCmdChange: (v: string) => void;
    onStartWatcher: () => void;
    onTargetBranchChange: (v: string) => void;
    onWorktreeNameChange: (v: string) => void;
    onShareProviderChange: (v: string) => void;
    onStartShare: () => void;
    onRunQuickTask: (label: string, command: string, target?: Site | null) => void;
    onConfirmMigrate: (target: Site) => void;
    onRunGitAction: (label: string, fn: () => Promise<string>) => Promise<boolean>;
    onOpenWorktreeDialog: () => void;
    onRefreshWorktrees: () => void;
    onJumpTerminal?: (path: string) => void;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    selected,
    activeTab,
    editorMode,
    editorText = $bindable(),
    editorLang,
    editorAriaLabel,
    isReadOnly,
    isEditorTab,
    envDirty,
    envLoading,
    envLoadError,
    statusMsg,
    statusError,
    inspectorTabs,
    foundEditors,
    resolvedEditor,
    pickedEditorId,
    siteMeta,
    siteTasks,
    tasksLoading,
    selectedWatchers,
    selectedShareTunnels,
    worktreeStacks,
    worktreeStacksLoading = false,
    watcherName,
    watcherCmd,
    gitBranches,
    targetBranch,
    worktreeName,
    shareProvider,
    shareProviderStatuses = [],
    shareStarting = false,
    shareError = '',
    siteMenuItems,
    onOpenSelectedSite,
    onOpenShell,
    onOpenEditor,
    onPickedEditorChange,
    onTabChange,
    onSaveEnv,
    onOpenTunnelAuth,
    onWatcherNameChange,
    onWatcherCmdChange,
    onStartWatcher,
    onTargetBranchChange,
    onWorktreeNameChange,
    onShareProviderChange,
    onStartShare,
    onRunQuickTask,
    onConfirmMigrate,
    onRunGitAction,
    onOpenWorktreeDialog,
    onRefreshWorktrees,
    onJumpTerminal,
    onRefresh,
    onLog,
  }: Props = $props();

  const gitHandlers = $derived(createGitWriteHandlers(onRefresh));
</script>

<section class="wb-pane flex-1">
  {#if !selected}
    <UiEmptyState
      icon="globe"
      title="Select a site"
      description="Choose a site from the list to inspect files, watchers, and share tunnels."
      centered={true}
    />
  {:else}
    <SiteInspectorHeader
      {selected}
      {foundEditors}
      {resolvedEditor}
      {pickedEditorId}
      {siteMenuItems}
      {onOpenSelectedSite}
      {onOpenShell}
      {onOpenEditor}
      {onPickedEditorChange}
      {onOpenWorktreeDialog}
      {onJumpTerminal}
    />

    <SiteMetaStrip {selected} {...siteMeta} />

    <div class="site-tabs-bar">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Site inspector"
        items={inspectorTabs}
        value={activeTab}
        onValueChange={onTabChange}
      />
      <div class="tabs-actions">
        {#if isEditorTab}
          {#if activeTab === 'env'}
            {#if envDirty}
              <UiStatusDot tone="warn" label="Unsaved" />
            {/if}
            <button
              class={['btn btn-sm', { 'btn-primary': Boolean(envDirty) }]}
              type="button"
              disabled={envLoading || Boolean(envLoadError)}
              onclick={onSaveEnv}
            >
              Save .env
            </button>
          {:else}
            <span class="mono muted ro-label">Read-only</span>
          {/if}
        {:else if activeTab === 'share'}
          <button class="btn btn-sm" type="button" onclick={onOpenTunnelAuth}>
            <Icon name="lock" size={12} />
            <span>Tunnel auth</span>
          </button>
        {/if}
      </div>
    </div>

    <div class="wb-body">
      {#if activeTab === 'worktrees'}
        <div class="wb-scroll">
          <SiteWorktreeList
            stacks={worktreeStacks}
            selectedDomain={selected.domain}
            loading={worktreeStacksLoading}
            onOpenLaunch={selected.git.isRepo ? onOpenWorktreeDialog : undefined}
            onRefresh={() => {
              onRefreshWorktrees();
              onRefresh();
            }}
            {onLog}
          />
        </div>
      {:else if activeTab === 'watchers' || activeTab === 'share'}
        <div class="wb-scroll">
          <SiteWatchersPanel
            {selected}
            watchers={selectedWatchers}
            shareTunnels={selectedShareTunnels}
            {siteTasks}
            {tasksLoading}
            {watcherName}
            {watcherCmd}
            {gitBranches}
            {targetBranch}
            {worktreeName}
            {shareProvider}
            {shareProviderStatuses}
            {shareStarting}
            {shareError}
            section={activeTab === 'share' ? 'share' : 'watchers'}
            {onWatcherNameChange}
            {onWatcherCmdChange}
            {onStartWatcher}
            {onTargetBranchChange}
            {onWorktreeNameChange}
            {onShareProviderChange}
            {onStartShare}
            {onRunQuickTask}
            {onConfirmMigrate}
            {onRunGitAction}
            {onRefresh}
            {onLog}
          />
          {#if activeTab === 'watchers' && selected.git.isRepo}
            <div class="git-write-wrap">
              <GitWriteControls
                repoPath={selected.path}
                currentBranch={selected.git.branch}
                branches={gitBranches}
                {...gitHandlers}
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
              onSaveEnv();
            }
          }}
        />
        <div
          class={['status-note mono truncate', { 'is-error': Boolean(statusError) }]}
          role="status"
          title={statusMsg}
        >
          {statusMsg}
        </div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .site-tabs-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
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
    background: var(--bg);
    font-size: 0.7857rem;
    color: var(--muted);
    flex: none;
  }
  .status-note.is-error {
    color: var(--red);
  }
  .git-write-wrap {
    margin-top: 12px;
  }
</style>
