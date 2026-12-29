<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState } from '../ui';
  import type { MailpitHTMLAuditReport } from '../../modules/services/api';

  interface Props {
    open: boolean;
    subject: string;
    report: MailpitHTMLAuditReport | null;
    loading: boolean;
    errorMsg: string;
    onClose: () => void;
  }

  let { open, subject, report, loading, errorMsg, onClose }: Props = $props();
</script>

<UiDialog {open} {onClose} ariaLabel="HTML link and accessibility audit" level="top" width="540px" padding="0">
  <div class="audit-head">
    <div class="min-w-0">
      <strong>HTML link &amp; accessibility check</strong>
      {#if subject}<div class="mono muted sub truncate">{subject}</div>{/if}
    </div>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close audit dialog" onclick={onClose} />
  </div>
  <div class="audit-body">
    {#if errorMsg}
      <div class="inline-banner err" role="alert">{errorMsg}</div>
    {:else if loading}
      <div class="muted sub">Checking links and accessibility attributes…</div>
    {:else if report}
      <div class="summary-bar mono">
        <span class={{ 'ok-txt': Boolean(report.passed), 'warn-txt': Boolean(!report.passed) }}>
          {report.passed ? 'Passed' : `${report.issues.length} issue(s)`}
        </span>
        <span class="muted">{report.linkCount} link(s) · {report.imageCount} image(s)</span>
      </div>
      {#if report.issues.length === 0}
        <UiEmptyState
          centered
          icon="check-circle"
          title="No issues detected"
          description="Links, alt text, and document metadata look clean."
        />
      {:else}
        <div class="issue-list">
          {#each report.issues as issue, i (`${issue.rule}-${i}`)}
            <div class="issue-row">
              <div class="issue-top">
                <span
                  class={[
                    'badge mono',
                    {
                      red: Boolean(issue.severity === 'err'),
                      warn: Boolean(issue.severity === 'warn'),
                      off: Boolean(issue.severity === 'info'),
                    },
                  ]}
                >
                  {issue.severity}
                </span>
                <span class="mono muted rule">{issue.rule}</span>
              </div>
              <div class="issue-msg">{issue.message}</div>
              {#if issue.snippet}
                <code class="issue-snip mono">{issue.snippet}</code>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</UiDialog>

<style>
  .audit-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .audit-body {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 14px;
    max-height: 70vh;
    overflow-y: auto;
  }
  .sub {
    font-size: 0.7857rem;
  }
  .summary-bar {
    display: flex;
    justify-content: space-between;
    font-size: 0.8571rem;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--border);
  }
  .ok-txt {
    color: var(--teal);
  }
  .warn-txt {
    color: var(--warn);
  }
  .issue-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .issue-row {
    display: flex;
    flex-direction: column;
    gap: 3px;
    padding: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .issue-top {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .rule {
    font-size: 0.7857rem;
  }
  .issue-msg {
    font-size: 0.8571rem;
    color: var(--text);
  }
  .issue-snip {
    font-size: 0.7857rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
</style>
