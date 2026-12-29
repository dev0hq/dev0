<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, UiStatusDot } from '../../components/ui';
  import { servicesApi } from '../../modules/services/api';
  import { sitesApi } from '../../modules/sites/api';
  import type { ProjectTask, ShareProviderStatus, ShareTunnelInfo, Site, WatcherStatus } from '../../lib/types';
  import SiteSharePanel from './SiteSharePanel.svelte';
  import './siteWatchersPanel.css';

  interface Props {
    selected: Site;
    watchers: WatcherStatus[];
    shareTunnels: ShareTunnelInfo[];
    siteTasks: ProjectTask[];
    tasksLoading?: boolean;
    watcherName: string;
    watcherCmd: string;
    gitBranches: string[];
    targetBranch: string;
    worktreeName: string;
    shareProvider: string;
    shareProviderStatuses?: ShareProviderStatus[];
    shareStarting?: boolean;
    shareError?: string;
    section?: 'all' | 'watchers' | 'share';
    onWatcherNameChange: (v: string) => void;
    onWatcherCmdChange: (v: string) => void;
    onStartWatcher: () => void;
    onTargetBranchChange: (v: string) => void;
    onWorktreeNameChange: (v: string) => void;
    onShareProviderChange: (v: string) => void;
    onStartShare: () => void;
    onRunQuickTask: (label: string, command: string, target: Site) => void;
    onConfirmMigrate: (target: Site) => void;
    onRunGitAction: (label: string, fn: () => Promise<string>) => Promise<boolean>;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    selected,
    watchers,
    shareTunnels,
    siteTasks,
    tasksLoading = false,
    watcherName,
    watcherCmd,
    gitBranches,
    targetBranch,
    worktreeName,
    shareProvider,
    shareProviderStatuses = [],
    shareStarting = false,
    shareError = '',
    section = 'all',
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
    onRefresh,
    onLog,
  }: Props = $props();

  let pendingGit = $state<{ label: string; title: string; message: string; fn: () => Promise<string> } | null>(null);

  const showWatchers = $derived(section === 'all' || section === 'watchers');
  const showShare = $derived(section === 'all' || section === 'share');
  const branchItems = $derived(gitBranches.map((br) => ({ value: br, label: br })));

  function requestGitOp(label: string, fn: () => Promise<string>, checkDirty: boolean) {
    if (checkDirty && selected.git.dirty > 0) {
      pendingGit = {
        label,
        title: `Run git ${label} with uncommitted changes?`,
        message: `${selected.domain} has ${selected.git.dirty} uncommitted change${selected.git.dirty === 1 ? '' : 's'}. Running ${label} may fail or overwrite work.`,
        fn,
      };
      return;
    }
    void onRunGitAction(label, fn);
  }
</script>

<div class={['site-panels', { dual: Boolean(section === 'all') }]}>
  {#if showWatchers}
    <section class="wb-section">
      <div class="section-head">
        <h2 class="section-title">Watchers</h2>
        <span class="mono muted sec-meta">{watchers.length} active</span>
      </div>

      {#if tasksLoading}
        <p class="empty-hint">Discovering project tasks…</p>
      {:else if siteTasks.length > 0}
        <div class="row-wrap task-row" aria-label="Discovered project tasks">
          {#each siteTasks as task (task.id)}
            <button
              class="btn btn-sm task-btn"
              type="button"
              title={task.description ? `${task.command} — ${task.description}` : task.command}
              onclick={() => {
                if (task.command === 'php artisan migrate') {
                  onConfirmMigrate(selected);
                } else {
                  onRunQuickTask(task.name, task.command, selected);
                }
              }}
            >
              <span class="muted task-src">{task.source}</span>
              <span class="mono">{task.name}</span>
            </button>
          {/each}
        </div>
      {:else}
        <p class="empty-hint">No runnable tasks found in package.json, composer.json, Makefile, or Taskfile.</p>
      {/if}

      <div class="row-wrap form-row">
        <input
          class="ui-input watcher-name"
          type="text"
          aria-label="Watcher name"
          placeholder="Name"
          value={watcherName}
          oninput={(e) => onWatcherNameChange((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          class="ui-input mono watcher-cmd"
          type="text"
          aria-label="Watcher command"
          placeholder="Command (e.g. php artisan queue:work)"
          value={watcherCmd}
          oninput={(e) => onWatcherCmdChange((e.currentTarget as HTMLInputElement).value)}
        />
        <button class="btn btn-sm btn-primary" type="button" onclick={onStartWatcher}>
          <Icon name="play" size={12} />
          <span>Start</span>
        </button>
      </div>

      {#if watchers.length === 0}
        <p class="empty-hint">No active watchers for {selected.name}.</p>
      {:else}
        <div class="flat-list">
          {#each watchers as w (w.id)}
            <div class="list-row watcher-row">
              <UiStatusDot tone={w.status === 'running' ? 'ok' : w.lastError ? 'err' : 'idle'} />
              <div class="list-row-main">
                <span class="mono list-row-title">{w.name}: {w.command}</span>
                <span class="list-row-sub mono">
                  {w.status}{w.pid > 0 ? ` · PID ${w.pid}` : ''}
                </span>
                {#if w.lastError}
                  <span class="err-hint">{w.lastError}</span>
                {/if}
              </div>
              {#if w.status === 'running'}
                <button
                  class="btn-icon"
                  type="button"
                  title="Stop {w.name}"
                  aria-label="Stop {w.name}"
                  onclick={() =>
                    servicesApi
                      .stopWatcher(w.id)
                      .then(onRefresh)
                      .catch((err) => onLog('watchers', 'err', String(err)))}
                >
                  <Icon name="stop" size={13} />
                </button>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </section>

    {#if selected.git.isRepo}
      <section class="wb-section git-section">
        <div class="section-head">
          <div class="row-gap-sm">
            <Icon name="git-branch" size={14} />
            <h2 class="section-title">Git</h2>
          </div>
          <UiStatusDot
            tone={selected.git.dirty > 0 ? 'warn' : 'ok'}
            label="{selected.git.branch} · {selected.git.summary}"
            mono={true}
          />
        </div>

        <div class="row-wrap form-row">
          <UiSelect
            items={branchItems}
            value={targetBranch}
            disabled={branchItems.length === 0}
            compact={true}
            mono={true}
            maxWidth="220px"
            placeholder="No branches"
            ariaLabel="Git branch"
            onValueChange={onTargetBranchChange}
          />
          <button
            class="btn btn-sm"
            type="button"
            disabled={!targetBranch}
            onclick={() => requestGitOp('checkout', () => sitesApi.gitCheckout(selected.path, targetBranch), true)}
          >
            Checkout
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => requestGitOp('pull', () => sitesApi.gitPull(selected.path), true)}
          >
            Pull
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => void onRunGitAction('stash', () => sitesApi.gitStash(selected.path, 'push'))}
          >
            Stash
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => void onRunGitAction('stash pop', () => sitesApi.gitStash(selected.path, 'pop'))}
          >
            Pop
          </button>
        </div>

        <div class="row-wrap form-row">
          <input
            class="ui-input mono wt-input"
            type="text"
            aria-label="New worktree branch name"
            placeholder="New worktree branch"
            value={worktreeName}
            oninput={(e) => onWorktreeNameChange((e.currentTarget as HTMLInputElement).value)}
          />
          <button
            class="btn btn-sm"
            type="button"
            disabled={!worktreeName.trim()}
            onclick={async () => {
              const ok = await onRunGitAction('worktree', () =>
                sitesApi.gitCreateWorktree(selected.path, worktreeName.trim()),
              );
              if (ok) onWorktreeNameChange('');
            }}
          >
            <Icon name="plus" size={12} />
            <span>Worktree</span>
          </button>
        </div>
      </section>
    {/if}
  {/if}

  {#if showShare}
    <SiteSharePanel
      {selected}
      {shareTunnels}
      {shareProvider}
      {shareProviderStatuses}
      {shareStarting}
      {shareError}
      splitTop={section === 'all'}
      {onShareProviderChange}
      {onStartShare}
      {onRefresh}
      {onLog}
    />
  {/if}
</div>

<ConfirmModal
  open={pendingGit !== null}
  title={pendingGit?.title ?? 'Proceed with git action?'}
  message={pendingGit?.message ?? ''}
  confirmLabel="Proceed"
  danger={true}
  onCancel={() => (pendingGit = null)}
  onConfirm={() => {
    const op = pendingGit;
    pendingGit = null;
    if (op) void onRunGitAction(op.label, op.fn);
  }}
/>
