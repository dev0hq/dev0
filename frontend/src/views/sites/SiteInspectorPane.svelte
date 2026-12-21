<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import {
    UiCodeEditor,
    UiDropdownMenu,
    UiEmptyState,
    UiSelect,
    UiStatusDot,
    UiTabs,
    type CodeEditorLang,
    type UiMenuItem,
    type UiTabItem,
  } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { sitesApi } from '../../modules/sites/api';
  import type { EditorInfo, ShareTunnelInfo, Site, WatcherStatus } from '../../lib/types';
  import GitWriteControls from './GitWriteControls.svelte';
  import SiteWatchersPanel from './SiteWatchersPanel.svelte';
  import type { EditorMode, InspectorTab } from './sitesViewHelpers';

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
    selectedWatchers: WatcherStatus[];
    selectedShareTunnels: ShareTunnelInfo[];
    watcherName: string;
    watcherCmd: string;
    gitBranches: string[];
    targetBranch: string;
    worktreeName: string;
    shareProvider: string;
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
    onJumpTerminal?: (path: string) => void;
    onJumpHttp?: (url: string) => void;
    onJumpLogs?: () => void;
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
    selectedWatchers,
    selectedShareTunnels,
    watcherName,
    watcherCmd,
    gitBranches,
    targetBranch,
    worktreeName,
    shareProvider,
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
    onJumpTerminal,
    onJumpHttp,
    onJumpLogs,
    onRefresh,
    onLog,
  }: Props = $props();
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
          onclick={onOpenSelectedSite}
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
          onclick={onOpenShell}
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
          <button class="btn btn-sm" type="button" onclick={() => onOpenEditor()}>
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
                onPickedEditorChange(next);
                onOpenEditor(next);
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
        onValueChange={onTabChange}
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
                onStageFiles={async (repo, paths) => {
                  await sitesApi.gitStageFiles(repo, paths);
                  onRefresh();
                }}
                onUnstageFiles={async (repo, paths) => {
                  await sitesApi.gitUnstageFiles(repo, paths);
                  onRefresh();
                }}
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
              onSaveEnv();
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

<style>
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
  .git-write-wrap {
    margin-top: 12px;
  }
</style>
