<script lang="ts">
  import { UiButton, UiFormField } from '../../components/ui';

  interface Props {
    streamKey: string;
    adding: boolean;
    onSubmit: (id: string, fieldsText: string) => void;
  }

  let { streamKey, adding, onSubmit }: Props = $props();

  let addId = $state('*');
  let addFieldsText = $state('{"event":"ping"}');
</script>

<form
  class="add-box"
  onsubmit={(e) => {
    e.preventDefault();
    onSubmit(addId, addFieldsText);
  }}
>
  <div class="add-row">
    <UiFormField label="Entry ID" forId="redis-xadd-id">
      <input id="redis-xadd-id" class="ui-input mono id-in" placeholder="*" bind:value={addId} />
    </UiFormField>
    <div class="flex-1 min-w-0">
      <UiFormField label="Fields (JSON object or field=value lines)" forId="redis-xadd-fields">
        <textarea
          id="redis-xadd-fields"
          class="ui-textarea mono fields-ta"
          rows="2"
          placeholder={'{"user":"ada","action":"login"}'}
          bind:value={addFieldsText}></textarea>
      </UiFormField>
    </div>
    <UiButton size="sm" type="submit" icon="plus" disabled={!streamKey.trim() || adding} loading={adding}>
      Append
    </UiButton>
  </div>
</form>

<style>
  .add-box {
    border-top: 1px solid var(--border);
    background: var(--bg);
    padding: 8px 12px;
    flex: none;
  }
  .add-row {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }
  .id-in {
    width: 100px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .fields-ta {
    width: 100%;
    font-size: 0.8571rem;
    resize: vertical;
  }
</style>
