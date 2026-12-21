<script lang="ts" module>
  export type { GitWorktreeEntry } from './GitWorktreesSection.svelte';
</script>

<script lang="ts">
  import { UiAlertDialog, UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import GitWorktreesSection, { type GitWorktreeEntry } from './GitWorktreesSection.svelte';

  interface Props {
    repoPath: string;
    currentBranch: string;
    branches: string[];
    dirtyFiles?: string[];
    worktrees?: GitWorktreeEntry[];
    disabled?: boolean;
    onStageFiles: (repoPath: string, paths: string[]) => Promise<void>;
    onUnstageFiles: (repoPath: string, paths: string[]) => Promise<void>;
    onCommit: (repoPath: string, message: string) => Promise<string>;
    onPush: (repoPath: string, remote: string, branch: string, setUpstream: boolean) => Promise<void>;
    onFetch: (repoPath: string, remote: string) => Promise<void>;
    onDeleteBranch: (repoPath: string, branch: string, force: boolean) => Promise<void>;
    onRefreshWorktrees: (repoPath: string) => Promise<GitWorktreeEntry[]>;
    onRemoveWorktree: (repoPath: string, wtPath: string, force: boolean) => Promise<void>;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    repoPath,
    currentBranch,
    branches,
    dirtyFiles = [],
    worktrees = [],
    disabled = false,
    onStageFiles,
    onUnstageFiles,
    onCommit,
    onPush,
    onFetch,
    onDeleteBranch,
    onRefreshWorktrees,
    onRemoveWorktree,
    onLog,
  }: Props = $props();

  let selectedPaths = $state<string[]>([]);
  let manualPath = $state('');
  let commitMessage = $state('');
  let lastCommitHash = $state('');
  let remote = $state('origin');
  let setUpstream = $state(false);
  let deleteTarget = $state('');
  let forceDeleteBranch = $state(false);
  let busyOp = $state('');
  let errorMsg = $state('');
  let confirmDeleteBranch = $state(false);
  let localWorktrees = $state<GitWorktreeEntry[] | null>(null);
  let lastRepoPath = '';

  $effect(() => {
    const cur = repoPath;
    if (lastRepoPath && lastRepoPath !== cur) {
      selectedPaths = [];
      manualPath = '';
      commitMessage = '';
      lastCommitHash = '';
      deleteTarget = '';
      forceDeleteBranch = false;
      errorMsg = '';
      localWorktrees = null;
    }
    lastRepoPath = cur;
  });

  const displayedWorktrees = $derived(localWorktrees ?? worktrees);
  const deletableBranchItems = $derived.by((): UiSelectItem[] =>
    branches
      .filter((br) => br && br !== currentBranch && br.toUpperCase() !== 'HEAD')
      .map((br) => ({ value: br, label: br })),
  );

  const effectivePaths = $derived.by(() => {
    const manual = manualPath
      .split(/[\n,]/)
      .map((s) => s.trim())
      .filter(Boolean);
    return Array.from(new Set([...selectedPaths, ...manual]));
  });

  const isBusy = $derived(disabled || busyOp !== '');

  function log(level: string, message: string) {
    onLog?.('git', level, message);
  }

  function togglePath(path: string, checked: boolean) {
    if (checked) {
      if (!selectedPaths.includes(path)) selectedPaths = [...selectedPaths, path];
    } else {
      selectedPaths = selectedPaths.filter((p) => p !== path);
    }
  }

  async function runOp(name: string, fn: () => Promise<void>) {
    errorMsg = '';
    busyOp = name;
    try {
      await fn();
    } catch (err) {
      const msg = String(err);
      errorMsg = msg;
      log('err', `${name} failed: ${msg}`);
    } finally {
      busyOp = '';
    }
  }

  function handleStage() {
    if (effectivePaths.length === 0) return;
    void runOp('stage', async () => {
      await onStageFiles(repoPath, effectivePaths);
      log('ok', `Staged ${effectivePaths.length} file${effectivePaths.length === 1 ? '' : 's'}`);
    });
  }

  function handleUnstage() {
    if (effectivePaths.length === 0) return;
    void runOp('unstage', async () => {
      await onUnstageFiles(repoPath, effectivePaths);
      log('info', `Unstaged ${effectivePaths.length} file${effectivePaths.length === 1 ? '' : 's'}`);
    });
  }

  function handleCommit() {
    const msg = commitMessage.trim();
    if (!msg) return;
    void runOp('commit', async () => {
      const hash = await onCommit(repoPath, msg);
      lastCommitHash = hash.slice(0, 8);
      commitMessage = '';
      selectedPaths = [];
      manualPath = '';
      log('ok', `Committed ${lastCommitHash}`);
    });
  }

  function handlePush() {
    void runOp('push', async () => {
      await onPush(repoPath, remote.trim() || 'origin', currentBranch, setUpstream);
      log('ok', `Pushed ${currentBranch || 'HEAD'} to ${remote.trim() || 'origin'}`);
    });
  }

  function handleFetch() {
    void runOp('fetch', async () => {
      await onFetch(repoPath, remote.trim() || 'origin');
      log('ok', `Fetched ${remote.trim() || 'origin'}`);
    });
  }

  function handleConfirmDeleteBranch() {
    const target = deleteTarget;
    confirmDeleteBranch = false;
    if (!target) return;
    void runOp('delete-branch', async () => {
      await onDeleteBranch(repoPath, target, forceDeleteBranch);
      deleteTarget = '';
      forceDeleteBranch = false;
      log('info', `Deleted branch ${target}`);
    });
  }

  function handleRefreshWorktrees() {
    void runOp('worktrees', async () => {
      localWorktrees = await onRefreshWorktrees(repoPath);
    });
  }

  function handleRemoveWorktree(wt: GitWorktreeEntry, force: boolean) {
    void runOp('remove-worktree', async () => {
      await onRemoveWorktree(repoPath, wt.path, force);
      localWorktrees = await onRefreshWorktrees(repoPath);
      log('info', `Removed worktree ${wt.path}`);
    });
  }
</script>

<div class="git-write-controls">
  {#if errorMsg}
    <div class="gw-error mono" role="alert">{errorMsg}</div>
  {/if}

  <section class="gw-block">
    <div class="gw-head">
      <h3 class="gw-title">Stage &amp; unstage</h3>
      {#if dirtyFiles.length > 0}
        <div class="row-gap-sm">
          <UiButton size="sm" variant="ghost" disabled={isBusy} onclick={() => (selectedPaths = [...dirtyFiles])}>
            Select all
          </UiButton>
          <UiButton
            size="sm"
            variant="ghost"
            disabled={isBusy || selectedPaths.length === 0}
            onclick={() => (selectedPaths = [])}
          >
            Clear
          </UiButton>
        </div>
      {/if}
    </div>

    {#if dirtyFiles.length > 0}
      <div class="gw-file-list">
        {#each dirtyFiles as file (file)}
          <label class="gw-file-row">
            <input
              type="checkbox"
              disabled={isBusy}
              checked={selectedPaths.includes(file)}
              onchange={(e) => togglePath(file, (e.currentTarget as HTMLInputElement).checked)}
            />
            <span class="mono gw-file-path">{file}</span>
          </label>
        {/each}
      </div>
    {/if}

    <div class="row-wrap gw-row">
      <input
        class="ui-input mono gw-grow"
        type="text"
        aria-label="Repo-relative paths to stage or unstage"
        placeholder="Paths (comma-separated, e.g. src/app.ts, README.md)"
        disabled={isBusy}
        bind:value={manualPath}
      />
      <UiButton
        size="sm"
        icon="plus"
        loading={busyOp === 'stage'}
        disabled={isBusy || effectivePaths.length === 0}
        onclick={handleStage}
      >
        Stage
      </UiButton>
      <UiButton
        size="sm"
        loading={busyOp === 'unstage'}
        disabled={isBusy || effectivePaths.length === 0}
        onclick={handleUnstage}
      >
        Unstage
      </UiButton>
    </div>
  </section>

  <section class="gw-block">
    <div class="gw-head">
      <h3 class="gw-title">Commit</h3>
      {#if lastCommitHash}
        <span class="mono muted gw-meta">Last: {lastCommitHash}</span>
      {/if}
    </div>
    <UiFormField label="Commit message" forId="gw-commit-msg">
      <textarea
        id="gw-commit-msg"
        class="ui-input gw-textarea"
        rows="2"
        placeholder="Describe staged changes"
        disabled={isBusy}
        bind:value={commitMessage}></textarea>
    </UiFormField>
    <div class="row-wrap gw-row">
      <UiButton
        variant="primary"
        size="sm"
        icon="check"
        loading={busyOp === 'commit'}
        disabled={isBusy || !commitMessage.trim()}
        onclick={handleCommit}
      >
        Commit
      </UiButton>
    </div>
  </section>

  <section class="gw-block">
    <div class="gw-head">
      <h3 class="gw-title">Remote sync</h3>
      <span class="mono muted gw-meta">{currentBranch || 'detached'}</span>
    </div>
    <div class="row-wrap gw-row">
      <input
        class="ui-input mono gw-remote"
        type="text"
        aria-label="Git remote name"
        placeholder="origin"
        disabled={isBusy}
        bind:value={remote}
      />
      <label class="gw-check">
        <input type="checkbox" disabled={isBusy} bind:checked={setUpstream} />
        <span>Set upstream (-u)</span>
      </label>
      <UiButton size="sm" icon="download" loading={busyOp === 'fetch'} disabled={isBusy} onclick={handleFetch}>
        Fetch
      </UiButton>
      <UiButton
        size="sm"
        variant="primary"
        icon="upload"
        loading={busyOp === 'push'}
        disabled={isBusy}
        onclick={handlePush}
      >
        Push
      </UiButton>
    </div>
  </section>

  <section class="gw-block">
    <div class="gw-head">
      <h3 class="gw-title">Delete branch</h3>
    </div>
    <div class="row-wrap gw-row">
      <UiSelect
        items={deletableBranchItems}
        value={deleteTarget}
        disabled={isBusy || deletableBranchItems.length === 0}
        compact={true}
        mono={true}
        maxWidth="220px"
        placeholder="Select branch"
        ariaLabel="Branch to delete"
        onValueChange={(v) => (deleteTarget = v)}
      />
      <label class="gw-check">
        <input type="checkbox" disabled={isBusy} bind:checked={forceDeleteBranch} />
        <span>Force (-D)</span>
      </label>
      <UiButton
        size="sm"
        variant="danger"
        icon="trash"
        loading={busyOp === 'delete-branch'}
        disabled={isBusy || !deleteTarget}
        onclick={() => (confirmDeleteBranch = true)}
      >
        Delete
      </UiButton>
    </div>
  </section>

  <GitWorktreesSection
    worktrees={displayedWorktrees}
    {isBusy}
    {busyOp}
    onRefresh={handleRefreshWorktrees}
    onRemove={handleRemoveWorktree}
  />
</div>

<UiAlertDialog
  open={confirmDeleteBranch}
  title="Delete branch {deleteTarget}?"
  description={forceDeleteBranch
    ? `Force-deleting "${deleteTarget}" (-D) discards unmerged local commits on that branch.`
    : `Deleting "${deleteTarget}" (-d) removes the local branch if it is fully merged.`}
  dismissible={busyOp === ''}
  onClose={() => (confirmDeleteBranch = false)}
>
  {#snippet actions()}
    <UiButton onclick={() => (confirmDeleteBranch = false)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={handleConfirmDeleteBranch}>
      {forceDeleteBranch ? 'Force delete' : 'Delete branch'}
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .git-write-controls {
    display: flex;
    flex-direction: column;
    gap: 14px;
    min-width: 0;
  }
  .gw-block {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 12px;
    border-top: 1px solid var(--border);
    min-width: 0;
  }
  .gw-block:first-of-type {
    padding-top: 0;
    border-top: none;
  }
  .gw-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .gw-title {
    margin: 0;
    font-size: 0.9286rem;
    font-weight: 600;
    color: var(--text);
  }
  .gw-meta {
    font-size: 0.7857rem;
  }
  .gw-row {
    gap: 6px;
    align-items: center;
  }
  .gw-grow {
    flex: 1;
    min-width: 180px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .gw-remote {
    width: 120px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .gw-textarea {
    resize: vertical;
    min-height: 56px;
    font-size: 0.8571rem;
    padding: 8px 10px;
  }
  .gw-check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .gw-check input[type='checkbox'] {
    accent-color: var(--accent);
  }
  .gw-file-list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    max-height: 180px;
    overflow: auto;
  }
  .gw-file-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    cursor: pointer;
  }
  .gw-file-row:last-child {
    border-bottom: none;
  }
  .gw-file-row input[type='checkbox'] {
    accent-color: var(--accent);
    flex: none;
  }
  .gw-file-path {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .gw-error {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--red);
    color: var(--red);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
</style>
