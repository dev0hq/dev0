<script lang="ts">
  import { UiButton, UiDropdownMenu, UiTabs, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { PullRequest, Site } from '../../lib/types';
  import type { ReviewCapabilities } from '../../modules/reviews/api';
  import type { WorktreeStack } from '../../modules/sites/api';
  import { isSafeHostname } from '../sites/sitesViewHelpers';

  interface Props {
    selectedPR: PullRequest;
    diffsCount: number;
    paneTabs: UiTabItem[];
    activeTab: 'conversation' | 'files' | 'checks';
    diffFilter: string;
    capabilities: ReviewCapabilities | null;
    actionBusy: string;
    matchedSite: Site | null;
    activeStack: WorktreeStack | null;
    reviewMenuItems: UiMenuItem[];
    onTabChange: (next: 'conversation' | 'files' | 'checks') => void;
    onOpenMerge: () => void;
    onOpenCILogs: (pr: PullRequest) => void;
    onLaunchStack?: (pr: PullRequest) => void;
    onTeardownStack?: (stack: WorktreeStack) => void;
    onClose: () => void;
  }

  let {
    selectedPR,
    diffsCount,
    paneTabs,
    activeTab,
    diffFilter = $bindable(),
    capabilities,
    actionBusy,
    matchedSite,
    activeStack,
    reviewMenuItems,
    onTabChange,
    onOpenMerge,
    onOpenCILogs,
    onLaunchStack,
    onTeardownStack,
    onClose,
  }: Props = $props();
</script>

<div class="wb-pane-head diff-head">
  <div class="row-gap min-w-0">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Pull request view mode"
      items={paneTabs}
      value={activeTab}
      onValueChange={(next) => onTabChange(next as 'conversation' | 'files' | 'checks')}
    />
    <span class="mono truncate diff-repo" title={capabilities?.notes || `${selectedPR.repo}#${selectedPR.number}`}>
      {selectedPR.repo}#{selectedPR.number}
    </span>
  </div>
  <div class="row-gap-sm diff-head-acts">
    {#if activeTab === 'files' && diffsCount > 0}
      <input
        class="ui-input diff-filter"
        type="text"
        aria-label="Filter diff files"
        placeholder="Filter files…"
        bind:value={diffFilter}
      />
    {/if}
    <UiDropdownMenu
      align="end"
      triggerClass="btn btn-sm btn-ghost"
      label="Review"
      showChevron={true}
      ariaLabel="Review actions"
      items={reviewMenuItems}
    />
    <UiButton
      size="sm"
      variant="primary"
      icon="git-branch"
      disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canMerge)}
      loading={actionBusy === 'merge'}
      onclick={onOpenMerge}
    >
      Merge
    </UiButton>
    <UiButton
      size="sm"
      variant="ghost"
      icon="terminal"
      disabled={capabilities !== null && !capabilities.canViewCILogs}
      onclick={() => onOpenCILogs(selectedPR)}
    >
      CI logs
    </UiButton>
    {#if activeStack}
      <UiButton
        size="sm"
        variant="ghost"
        icon="external"
        title="Open {activeStack.tlsEnabled ? 'https' : 'http'}://{activeStack.domain}"
        onclick={() => {
          if (isSafeHostname(activeStack.domain)) {
            void coreApi.openURL(`${activeStack.tlsEnabled ? 'https' : 'http'}://${activeStack.domain}`);
          }
        }}
      >
        {activeStack.domain}
      </UiButton>
      {#if onTeardownStack}
        <UiButton size="sm" variant="danger" icon="trash" onclick={() => onTeardownStack(activeStack)}>
          Teardown
        </UiButton>
      {/if}
    {:else if matchedSite && selectedPR.headBranch && onLaunchStack}
      <UiButton
        size="sm"
        variant="ghost"
        icon="layers"
        title="Launch ephemeral worktree stack for {selectedPR.headBranch}"
        onclick={() => onLaunchStack(selectedPR)}
      >
        Launch stack
      </UiButton>
    {/if}
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close diff" title="Close (Esc)" onclick={onClose} />
  </div>
</div>

<style>
  .diff-head {
    flex-wrap: nowrap;
    gap: 10px;
  }
  .diff-head-acts {
    flex: none;
  }
  .diff-repo {
    color: var(--text-2);
    font-weight: 600;
  }
  .diff-filter {
    height: var(--input-h-sm);
    width: 140px;
    font-size: 0.8571rem;
  }
</style>
