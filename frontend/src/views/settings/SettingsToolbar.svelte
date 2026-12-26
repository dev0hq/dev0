<script lang="ts">
  import { UiButton, UiToolbar } from '../../components/ui';

  interface Props {
    saveFailed: boolean;
    saveState: string;
    isDirty: boolean;
    saving: boolean;
    hardError: string;
    onDiscard: () => void;
    onSave: () => void;
  }

  let { saveFailed, saveState, isDirty, saving, hardError, onDiscard, onSave }: Props = $props();
</script>

<UiToolbar title="Settings">
  {#snippet meta()}
    {#if saveFailed && saveState}
      <span class="badge err">{saveState}</span>
    {:else if isDirty}
      <span class="badge warn">Unsaved changes</span>
    {:else if saveState}
      <span class="badge ok">{saveState}</span>
    {/if}
  {/snippet}
  {#snippet actions()}
    {#if isDirty}<UiButton size="sm" variant="ghost" onclick={onDiscard}>Discard</UiButton>{/if}
    <UiButton
      variant="primary"
      size="sm"
      disabled={saving || Boolean(hardError)}
      title={hardError || 'Save settings (Ctrl+S)'}
      onclick={onSave}
    >
      {saving ? 'Saving…' : 'Save settings'}
    </UiButton>
  {/snippet}
</UiToolbar>
