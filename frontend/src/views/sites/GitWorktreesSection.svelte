<script lang="ts" module>
  export interface GitWorktreeEntry {
    path: string;
    head: string;
    branch: string;
    isMain: boolean;
    detached: boolean;
    bare: boolean;
    locked: boolean;
    prunable: boolean;
  }
</script>

<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiAlertDialog, UiButton } from '../../components/ui';

  interface Props {
    worktrees: GitWorktreeEntry[];
    isBusy: boolean;
    busyOp: string;
    onRefresh: () => void;
    onRemove: (wt: GitWorktreeEntry, force: boolean) => void;
  }

  let { worktrees, isBusy, busyOp, onRefresh, onRemove }: Props = $props();

  let forceRemoveWorktree = $state(false);
  let pendingWorktree = $state<GitWorktreeEntry | null>(null);

  function handleConfirmRemove() {
    const wt = pendingWorktree;
    const force = forceRemoveWorktree;
    pendingWorktree = null;
    forceRemoveWorktree = false;
    if (wt) onRemove(wt, force);
  }
</script>

<section class="gw-block">
  <div class="gw-head">
    <div class="row-gap-sm">
      <Icon name="git-branch" size={13} />
      <h3 class="gw-title">Worktrees</h3>
    </div>
    <UiButton
      size="sm"
      variant="ghost"
      icon="refresh"
      loading={busyOp === 'worktrees'}
      disabled={isBusy}
      onclick={onRefresh}
    >
      Refresh
    </UiButton>
  </div>

  {#if worktrees.length === 0}
    <p class="gw-empty">No worktrees loaded.</p>
  {:else}
    <div class="gw-wt-list">
      {#each worktrees as wt (wt.path)}
        <div class="gw-wt-row">
          <div class="gw-wt-meta">
            <span class="mono gw-wt-branch">
              {wt.branch || (wt.detached ? 'detached' : 'bare')}
              {#if wt.isMain}<span class="gw-badge">main</span>{/if}
              {#if wt.locked}<span class="gw-badge">locked</span>{/if}
              {#if wt.prunable}<span class="gw-badge gw-badge-warn">prunable</span>{/if}
            </span>
            <span class="mono muted gw-wt-path" title={wt.path}>{wt.path}</span>
          </div>
          <UiButton
            size="sm"
            variant="danger"
            icon="trash"
            ariaLabel="Remove worktree {wt.path}"
            disabled={isBusy || wt.isMain}
            onclick={() => (pendingWorktree = wt)}
          >
            Remove
          </UiButton>
        </div>
      {/each}
    </div>
  {/if}
</section>

<UiAlertDialog
  open={pendingWorktree !== null}
  title="Remove linked worktree?"
  description={pendingWorktree ? `This removes the linked worktree at ${pendingWorktree.path}.` : ''}
  dismissible={busyOp === ''}
  onClose={() => (pendingWorktree = null)}
>
  {#snippet body()}
    <label class="gw-check">
      <input type="checkbox" bind:checked={forceRemoveWorktree} />
      <span>Force removal even if worktree has modified or untracked files</span>
    </label>
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={() => (pendingWorktree = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={handleConfirmRemove}>Remove worktree</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .gw-block {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 12px;
    border-top: 1px solid var(--border);
    min-width: 0;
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
  .gw-wt-list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    max-height: 180px;
    overflow: auto;
  }
  .gw-wt-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
  }
  .gw-wt-row:last-child {
    border-bottom: none;
  }
  .gw-wt-meta {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .gw-wt-branch {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text);
  }
  .gw-wt-path {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .gw-badge {
    font-size: 0.7857rem;
    padding: 1px 6px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border);
    color: var(--text-2);
    background: var(--surface);
  }
  .gw-badge-warn {
    color: var(--accent);
    border-color: var(--accent-border);
    background: var(--accent-bg);
  }
  .gw-empty {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--muted);
  }
</style>
