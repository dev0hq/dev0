<script lang="ts">
  import { UiAlertDialog, UiButton } from '../../components/ui';
  import type { PullRequest, Site } from '../../lib/types';
  import type { WorktreeStack } from '../../modules/sites/api';
  import SiteWorktreeDialog from '../sites/SiteWorktreeDialog.svelte';

  interface Props {
    launchTarget: { pr: PullRequest; site: Site } | null;
    teardownTarget: WorktreeStack | null;
    teardownBusy?: boolean;
    teardownError?: string;
    onCloseLaunch: () => void;
    onProvisioned: (stack: WorktreeStack) => void;
    onCancelTeardown: () => void;
    onConfirmTeardown: (force: boolean) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    launchTarget,
    teardownTarget,
    teardownBusy = false,
    teardownError = '',
    onCloseLaunch,
    onProvisioned,
    onCancelTeardown,
    onConfirmTeardown,
    onLog,
  }: Props = $props();

  let forceTeardown = $state(false);

  $effect(() => {
    if (!teardownTarget) forceTeardown = false;
  });
</script>

<SiteWorktreeDialog
  open={launchTarget !== null}
  site={launchTarget?.site ?? null}
  initialBranch={launchTarget?.pr.headBranch ?? ''}
  onClose={onCloseLaunch}
  {onProvisioned}
  {onLog}
/>

<UiAlertDialog
  open={teardownTarget !== null}
  title={`Teardown "${teardownTarget?.domain ?? ''}"?`}
  description="This removes the linked Git worktree, leaf TLS certificate, registered site route, and metadata record."
  dismissible={!teardownBusy}
  onClose={onCancelTeardown}
>
  {#snippet body()}
    {#if teardownTarget}
      <div class="rwt-details mono">
        <div><strong>Worktree:</strong> {teardownTarget.worktreePath}</div>
        {#if teardownTarget.clonedDb}
          <div class="rwt-warn">
            <strong>Cloned DB (will be dropped):</strong>
            {teardownTarget.clonedDb}
            {#if teardownTarget.dbEngine}({teardownTarget.dbEngine}){/if}
          </div>
        {/if}
      </div>
    {/if}
    <label class="rwt-check">
      <input type="checkbox" bind:checked={forceTeardown} />
      <span>Force teardown (ignore dirty files or missing DB connection)</span>
    </label>
    {#if teardownError}
      <div class="rwt-err" role="alert">{teardownError}</div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={teardownBusy} onclick={onCancelTeardown}>Cancel</UiButton>
    <UiButton
      size="sm"
      variant="danger"
      icon="trash"
      loading={teardownBusy}
      onclick={() => onConfirmTeardown(forceTeardown)}
    >
      Teardown stack
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .rwt-details {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .rwt-warn {
    color: var(--red);
  }
  .rwt-check {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .rwt-check input[type='checkbox'] {
    accent-color: var(--accent);
  }
  .rwt-err {
    padding: 8px 10px;
    border: 1px solid var(--red-border);
    border-radius: var(--radius-md);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
</style>
