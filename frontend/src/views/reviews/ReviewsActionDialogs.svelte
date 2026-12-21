<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import { UiAlertDialog, UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { GitAccount, PullRequest } from '../../lib/types';
  import type { DirtyCheckoutTarget, MergeMethod, WorktreeCleanupTarget } from './reviewsHelpers';

  interface Props {
    selectedPR: PullRequest | null;
    actionBusy: string;
    removeTarget: GitAccount | null;
    dirtyCheckoutTarget: DirtyCheckoutTarget | null;
    worktreeCleanupTarget: WorktreeCleanupTarget | null;
    worktreeCleanupBusy?: boolean;
    approveDialogOpen: boolean;
    approveBody: string;
    requestChangesDialogOpen: boolean;
    requestChangesBody: string;
    requestChangesErr: string;
    commentDialogOpen: boolean;
    commentBody: string;
    commentErr: string;
    mergeDialogOpen: boolean;
    mergeMethod: MergeMethod;
    onCancelRemove: () => void;
    onConfirmRemove: () => void;
    onCancelDirtyCheckout: () => void;
    onConfirmDirtyCheckout: () => void;
    onConfirmWorktreeCheckout: () => void;
    onCancelWorktreeCleanup: () => void;
    onConfirmWorktreeCleanup: (force: boolean) => void;
    onCloseApprove: () => void;
    onSubmitApprove: () => void;
    onCloseRequestChanges: () => void;
    onSubmitRequestChanges: () => void;
    onCloseComment: () => void;
    onSubmitComment: () => void;
    onCloseMerge: () => void;
    onSubmitMerge: () => void;
  }

  let {
    selectedPR,
    actionBusy,
    removeTarget,
    dirtyCheckoutTarget,
    worktreeCleanupTarget,
    worktreeCleanupBusy = false,
    approveDialogOpen,
    approveBody = $bindable(),
    requestChangesDialogOpen,
    requestChangesBody = $bindable(),
    requestChangesErr,
    commentDialogOpen,
    commentBody = $bindable(),
    commentErr,
    mergeDialogOpen,
    mergeMethod = $bindable(),
    onCancelRemove,
    onConfirmRemove,
    onCancelDirtyCheckout,
    onConfirmDirtyCheckout,
    onConfirmWorktreeCheckout,
    onCancelWorktreeCleanup,
    onConfirmWorktreeCleanup,
    onCloseApprove,
    onSubmitApprove,
    onCloseRequestChanges,
    onSubmitRequestChanges,
    onCloseComment,
    onSubmitComment,
    onCloseMerge,
    onSubmitMerge,
  }: Props = $props();

  const mergeMethodItems: UiSelectItem[] = [
    { value: 'merge', label: 'Create a merge commit' },
    { value: 'squash', label: 'Squash and merge' },
    { value: 'rebase', label: 'Rebase and merge' },
  ];
</script>

<ConfirmModal
  open={removeTarget !== null}
  title={`Remove "${removeTarget?.label ?? ''}"?`}
  message="This removes the account reference and deletes its stored access token from OS keyring."
  confirmLabel="Remove account"
  danger={true}
  onCancel={onCancelRemove}
  onConfirm={onConfirmRemove}
/>

<UiAlertDialog
  open={dirtyCheckoutTarget !== null}
  title={`Uncommitted changes in ${dirtyCheckoutTarget?.site.domain ?? ''}`}
  description={`"${dirtyCheckoutTarget?.site.domain ?? ''}" has ${dirtyCheckoutTarget?.site.git.dirty ?? 0} uncommitted change(s). Checkout "${dirtyCheckoutTarget?.pr.headBranch ?? ''}" in a clean sibling worktree to preserve your active working tree.`}
  onClose={onCancelDirtyCheckout}
>
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" onclick={onCancelDirtyCheckout}>Cancel</UiButton>
    <UiButton size="sm" variant="danger" onclick={onConfirmDirtyCheckout}>Checkout anyway</UiButton>
    <UiButton size="sm" variant="primary" icon="git-branch" onclick={onConfirmWorktreeCheckout}>
      Checkout in new worktree…
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={worktreeCleanupTarget !== null}
  title={`Clean up review worktree for "${worktreeCleanupTarget?.branch ?? ''}"?`}
  description="This pull request was merged. Remove the disposable review worktree now, or keep it on disk."
  dismissible={!worktreeCleanupBusy}
  onClose={onCancelWorktreeCleanup}
>
  {#snippet body()}
    {#if worktreeCleanupTarget}
      <div class="mono muted wt-cleanup-path">{worktreeCleanupTarget.worktreePath}</div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={worktreeCleanupBusy} onclick={onCancelWorktreeCleanup}>
      Keep worktree
    </UiButton>
    <UiButton
      size="sm"
      variant="danger"
      icon="trash"
      loading={worktreeCleanupBusy}
      onclick={() => onConfirmWorktreeCleanup(false)}
    >
      Remove worktree
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={approveDialogOpen}
  title={`Approve ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}?`}
  description="Submit an approval review for this pull/merge request."
  dismissible={actionBusy !== 'approve'}
  onClose={onCloseApprove}
>
  {#snippet body()}
    <UiFormField label="Optional comment" forId="reviews-approve-body">
      <textarea
        id="reviews-approve-body"
        class="ui-textarea w-full"
        rows="3"
        placeholder="Looks good to me"
        bind:value={approveBody}></textarea>
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={actionBusy === 'approve'} onclick={onCloseApprove}>Cancel</UiButton>
    <UiButton size="sm" variant="primary" loading={actionBusy === 'approve'} onclick={onSubmitApprove}>
      Approve
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={requestChangesDialogOpen}
  title={`Request changes on ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}`}
  description={selectedPR?.provider === 'gitlab'
    ? 'GitLab CE lacks a formal request-changes state. This posts a clearly prefixed MR note.'
    : 'Submit a formal Request Changes review. A comment is required.'}
  dismissible={actionBusy !== 'request_changes'}
  onClose={onCloseRequestChanges}
>
  {#snippet body()}
    <UiFormField label="Requested changes" forId="reviews-req-changes-body" error={requestChangesErr || undefined}>
      <textarea
        id="reviews-req-changes-body"
        class="ui-textarea w-full"
        rows="4"
        placeholder="Describe what needs to be changed before approval…"
        bind:value={requestChangesBody}></textarea>
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={actionBusy === 'request_changes'} onclick={onCloseRequestChanges}>
      Cancel
    </UiButton>
    <UiButton size="sm" variant="danger" loading={actionBusy === 'request_changes'} onclick={onSubmitRequestChanges}>
      Request changes
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiDialog
  open={commentDialogOpen}
  title={`Comment on ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}`}
  description="Post a conversation comment on this pull/merge request."
  width="520px"
  dismissible={actionBusy !== 'comment'}
  onClose={onCloseComment}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      onSubmitComment();
    }}
  >
    <UiFormField label="Comment" forId="reviews-comment-body" error={commentErr || undefined}>
      <textarea
        id="reviews-comment-body"
        class="ui-textarea w-full"
        rows="5"
        placeholder="Write your review comment…"
        bind:value={commentBody}></textarea>
    </UiFormField>
    <div class="form-actions">
      <UiButton size="sm" variant="ghost" disabled={actionBusy === 'comment'} onclick={onCloseComment}>Cancel</UiButton>
      <UiButton type="submit" size="sm" variant="primary" loading={actionBusy === 'comment'}>Post comment</UiButton>
    </div>
  </form>
</UiDialog>

<UiAlertDialog
  open={mergeDialogOpen}
  title={`Merge ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}?`}
  description="This action merges the branch on the remote repository and cannot be undone from dev0."
  dismissible={actionBusy !== 'merge'}
  onClose={onCloseMerge}
>
  {#snippet body()}
    <UiFormField label="Merge strategy" forId="reviews-merge-strategy">
      <UiSelect
        id="reviews-merge-strategy"
        fullWidth
        ariaLabel="Merge strategy"
        items={mergeMethodItems}
        value={mergeMethod}
        onValueChange={(v) => (mergeMethod = v as MergeMethod)}
      />
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={actionBusy === 'merge'} onclick={onCloseMerge}>Cancel</UiButton>
    <UiButton size="sm" variant="primary" loading={actionBusy === 'merge'} onclick={onSubmitMerge}>
      Confirm merge
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .wt-cleanup-path {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
</style>
