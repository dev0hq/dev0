<script lang="ts">
  import { UiAlertDialog, UiButton, UiCodeEditor } from '../../components/ui';

  interface Props {
    pendingCount: number;
    saveError: string;
    validationErrors: string[];
    previewBusy: boolean;
    hasPreviewStmts: boolean;
    saving: boolean;
    isReadOnly: boolean;
    hasOpenInQuery: boolean;
    prodConfirmOpen: boolean;
    confirmTableLabel: string;
    executableStmts: string[];
    onPreviewSql: () => void;
    onCopySql: () => void;
    onOpenInQuery: () => void;
    onDiscard: () => void;
    onSave: () => void;
    onCloseProdConfirm: () => void;
    onConfirmProdSave: () => void;
  }

  let {
    pendingCount,
    saveError,
    validationErrors,
    previewBusy,
    hasPreviewStmts,
    saving,
    isReadOnly,
    hasOpenInQuery,
    prodConfirmOpen,
    confirmTableLabel,
    executableStmts,
    onPreviewSql,
    onCopySql,
    onOpenInQuery,
    onDiscard,
    onSave,
    onCloseProdConfirm,
    onConfirmProdSave,
  }: Props = $props();
</script>

{#if pendingCount > 0 || saveError}
  <div class="dirty-bar row-between row-wrap" role="region" aria-label="Pending table changes">
    <div class="row-gap row-wrap min-w-0">
      <span class="badge warn">{pendingCount} pending change{pendingCount === 1 ? '' : 's'}</span>
      {#if saveError}
        <span class="field-error truncate" title={saveError}>{saveError}</span>
      {:else if validationErrors.length > 0}
        <span class="field-error truncate" title={validationErrors[0]}>{validationErrors[0]}</span>
      {:else if previewBusy}
        <span class="muted hint-sm">Updating SQL preview…</span>
      {/if}
    </div>
    <div class="row-gap row-wrap">
      <UiButton size="sm" variant="ghost" icon="code" onclick={onPreviewSql}>Preview SQL</UiButton>
      <UiButton size="sm" variant="ghost" icon="copy" disabled={!hasPreviewStmts} onclick={onCopySql}>
        Copy SQL
      </UiButton>
      {#if hasOpenInQuery}
        <UiButton size="sm" variant="ghost" icon="external" disabled={!hasPreviewStmts} onclick={onOpenInQuery}>
          Open in Query
        </UiButton>
      {/if}
      <UiButton size="sm" disabled={saving} onclick={onDiscard}>Discard</UiButton>
      <UiButton
        size="sm"
        variant="primary"
        icon="save"
        loading={saving}
        disabled={isReadOnly || validationErrors.length > 0}
        onclick={onSave}
      >
        Save Changes
      </UiButton>
    </div>
  </div>
{/if}

<UiAlertDialog
  open={prodConfirmOpen}
  title={`Apply DDL to production "${confirmTableLabel}"?`}
  description={`Execute ${executableStmts.length} DDL statement${executableStmts.length === 1 ? '' : 's'} on this production connection? Schema changes may lock tables or alter data irreversibly.`}
  dismissible={!saving}
  initialFocus=".prod-cancel"
  width="560px"
  onClose={onCloseProdConfirm}
>
  {#snippet body()}
    <div class="confirm-sql">
      <UiCodeEditor
        value={executableStmts.join('\n\n')}
        lang="sql"
        readOnly={true}
        minHeight="100px"
        maxHeight="220px"
        ariaLabel="DDL statements to execute"
      />
    </div>
  {/snippet}
  {#snippet actions()}
    <UiButton className="prod-cancel" disabled={saving} onclick={onCloseProdConfirm}>Cancel</UiButton>
    <UiButton variant="danger" loading={saving} onclick={onConfirmProdSave}>Apply to production</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .dirty-bar {
    padding: 8px 12px;
    background: var(--surface);
    border-top: 1px solid var(--border-strong);
    box-shadow: var(--shadow-sm);
    z-index: var(--z-sticky);
    flex: none;
  }
  .hint-sm {
    font-size: 0.7857rem;
  }
  .confirm-sql {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-deep);
  }
</style>
