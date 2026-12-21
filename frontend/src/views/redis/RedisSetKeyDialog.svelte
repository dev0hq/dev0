<script lang="ts">
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';

  interface Props {
    open: boolean;
    title: string;
    keyName: string;
    keyValue: string;
    keyTTL: number;
    onKeyNameChange: (val: string) => void;
    onKeyValueChange: (val: string) => void;
    onKeyTTLChange: (val: number) => void;
    onClose: () => void;
    onSave: () => void;
  }

  let {
    open,
    title,
    keyName,
    keyValue,
    keyTTL,
    onKeyNameChange,
    onKeyValueChange,
    onKeyTTLChange,
    onClose,
    onSave,
  }: Props = $props();
</script>

<UiDialog {open} {onClose} {title} width="520px">
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      onSave();
    }}
  >
    <div class="form-grid-2">
      <UiFormField label="Key name" forId="redis-edit-key" required>
        <input
          id="redis-edit-key"
          class="ui-input mono"
          placeholder="app:feature:flag"
          value={keyName}
          oninput={(e) => onKeyNameChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField label="TTL seconds (0 = keep)" forId="redis-edit-ttl">
        <input
          id="redis-edit-ttl"
          class="ui-input mono"
          type="number"
          value={keyTTL}
          oninput={(e) => onKeyTTLChange(Number((e.currentTarget as HTMLInputElement).value))}
        />
      </UiFormField>
    </div>
    <UiFormField label="Value" forId="redis-edit-val">
      <textarea
        id="redis-edit-val"
        class="ui-textarea mono key-val-ta"
        rows="6"
        placeholder="Value"
        value={keyValue}
        oninput={(e) => onKeyValueChange((e.currentTarget as HTMLTextAreaElement).value)}></textarea>
    </UiFormField>
    <div class="form-actions">
      <UiButton onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={!keyName.trim()}>Save key</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .key-val-ta {
    width: 100%;
    resize: vertical;
  }
</style>
