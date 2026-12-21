<script lang="ts">
  import { UiButton, UiCodeEditor, UiDialog } from '../../components/ui';
  import type { PullRequest } from '../../lib/types';
  import { isScopeDeniedMessage } from './reviewsHelpers';

  interface Props {
    open: boolean;
    target: PullRequest | null;
    text: string;
    loading: boolean;
    error: string;
    onClose: () => void;
    onRefresh: (pr: PullRequest) => void;
    onCopyLogs: (text: string) => void;
    onUpdatePAT: () => void;
  }

  let { open, target, text, loading, error, onClose, onRefresh, onCopyLogs, onUpdatePAT }: Props = $props();
</script>

<UiDialog
  {open}
  title={`CI logs · ${target?.repo ?? ''}#${target?.number ?? ''}`}
  description="Bounded preview (up to 1 MiB) of check runs and pipeline job logs."
  width="860px"
  {onClose}
>
  <div class="stack">
    <div class="row-between">
      <span class="acct-count mono">{target?.headBranch || 'HEAD'}</span>
      <div class="row-gap-sm">
        <UiButton
          size="sm"
          icon="refresh"
          {loading}
          disabled={loading || !target}
          onclick={() => target && onRefresh(target)}
        >
          Refresh
        </UiButton>
        <UiButton size="sm" variant="ghost" icon="copy" disabled={!text} onclick={() => onCopyLogs(text)}>
          Copy logs
        </UiButton>
      </div>
    </div>

    {#if error}
      <div class="inline-banner err" role="alert">
        <span class="ci-err-text">{error}</span>
        {#if isScopeDeniedMessage(error)}
          <UiButton size="sm" icon="key" onclick={onUpdatePAT}>Update PAT</UiButton>
        {/if}
      </div>
    {/if}

    {#if loading}
      <div class="stack-sm">
        <div class="skel row-skel"></div>
        <div class="skel pr-skel"></div>
      </div>
    {:else if text}
      <div class="ci-logs-wrap">
        <UiCodeEditor
          value={text}
          lang="text"
          readOnly
          lineNumbers={false}
          maxHeight="460px"
          ariaLabel="CI logs output"
        />
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .acct-count {
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .row-skel {
    height: 40px;
    width: 100%;
  }
  .pr-skel {
    height: 52px;
    width: 100%;
  }
  .ci-err-text {
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .ci-logs-wrap {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-deep);
  }
</style>
