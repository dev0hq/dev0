<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { makeKvRow, type KvRow } from './httpHelpers';

  interface Props {
    rows: KvRow[];
    keyPlaceholder?: string;
    valuePlaceholder?: string;
    addLabel?: string;
    ariaLabel?: string;
    onChange: (next: KvRow[]) => void;
    onSendShortcut?: (e: KeyboardEvent) => void;
  }

  let {
    rows,
    keyPlaceholder = 'Key',
    valuePlaceholder = 'Value',
    addLabel = 'Add row',
    ariaLabel = 'Key-value pairs',
    onChange,
    onSendShortcut,
  }: Props = $props();

  function updateRow(id: string, patch: Partial<KvRow>) {
    onChange(rows.map((r) => (r.id === id ? { ...r, ...patch } : r)));
  }

  function removeRow(id: string) {
    onChange(rows.filter((r) => r.id !== id));
  }

  function addRow() {
    onChange([...rows, makeKvRow('', '', true)]);
  }
</script>

<div class="kv-wrap" role="region" aria-label={ariaLabel}>
  <div class="kv-list">
    {#each rows as row (row.id)}
      <div class={['kv-row-item', { 'kv-disabled': Boolean(!row.enabled) }]}>
        <input
          type="checkbox"
          class="kv-check"
          aria-label={`Enable ${row.key || 'row'}`}
          checked={row.enabled}
          onchange={(e) => updateRow(row.id, { enabled: (e.currentTarget as HTMLInputElement).checked })}
        />
        <input
          class="ui-input mono kv-in"
          type="text"
          aria-label={keyPlaceholder}
          placeholder={keyPlaceholder}
          value={row.key}
          oninput={(e) => updateRow(row.id, { key: (e.currentTarget as HTMLInputElement).value })}
          onkeydown={onSendShortcut}
        />
        <input
          class="ui-input mono kv-in kv-val"
          type="text"
          aria-label={valuePlaceholder}
          placeholder={valuePlaceholder}
          value={row.value}
          oninput={(e) => updateRow(row.id, { value: (e.currentTarget as HTMLInputElement).value })}
          onkeydown={onSendShortcut}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="trash"
          title="Remove row"
          ariaLabel={`Remove ${row.key || 'row'}`}
          onclick={() => removeRow(row.id)}
        />
      </div>
    {/each}
  </div>
  <div class="kv-foot">
    <UiButton size="sm" variant="ghost" icon="plus" onclick={addRow}>{addLabel}</UiButton>
  </div>
</div>

<style>
  .kv-wrap {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: auto;
    background: var(--bg);
  }
  .kv-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px 4px;
  }
  .kv-row-item {
    display: grid;
    grid-template-columns: 18px minmax(110px, 0.9fr) minmax(130px, 1.3fr) auto;
    align-items: center;
    gap: 6px;
  }
  .kv-row-item.kv-disabled {
    opacity: 0.55;
  }
  .kv-check {
    margin: 0;
    cursor: pointer;
    accent-color: var(--accent);
  }
  .kv-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    min-width: 0;
  }
  .kv-foot {
    padding: 4px 10px 8px;
    flex: none;
  }
</style>
