<script lang="ts">
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';
  import type { SFTPEntry } from '../../lib/types';

  export interface SftpPromptState {
    kind: 'mkdir' | 'rename' | 'chmod';
    entry: SFTPEntry | null;
    value: string;
    error: string;
  }

  interface Props {
    prompt: SftpPromptState | null;
    onClose: () => void;
    onChangeValue: (val: string) => void;
    onSubmit: () => void;
  }

  let { prompt, onClose, onChangeValue, onSubmit }: Props = $props();

  const promptTitle = $derived.by(() => {
    if (!prompt) return '';
    if (prompt.kind === 'mkdir') return 'New remote folder';
    if (prompt.kind === 'rename') return `Rename "${prompt.entry?.name ?? ''}"`;
    return `Chmod "${prompt.entry?.name ?? ''}"`;
  });

  const promptLabel = $derived.by(() => {
    if (!prompt) return '';
    if (prompt.kind === 'mkdir') return 'Folder name';
    if (prompt.kind === 'rename') return 'New name';
    return 'Octal mode (e.g. 0644, 0755)';
  });
</script>

<UiDialog open={prompt !== null} title={promptTitle} width="400px" {onClose}>
  {#if prompt}
    <form
      class="sftp-prompt-form"
      onsubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      <UiFormField label={promptLabel} forId="sftp-prompt-input" error={prompt.error || undefined}>
        <input
          id="sftp-prompt-input"
          class="ui-input mono w-full"
          type="text"
          spellcheck="false"
          value={prompt.value}
          oninput={(e) => onChangeValue((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <div class="sftp-prompt-actions">
        <UiButton size="sm" variant="ghost" onclick={onClose}>Cancel</UiButton>
        <UiButton type="submit" size="sm" variant="primary" disabled={!prompt.value.trim()}>Apply</UiButton>
      </div>
    </form>
  {/if}
</UiDialog>

<style>
  .sftp-prompt-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .sftp-prompt-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
