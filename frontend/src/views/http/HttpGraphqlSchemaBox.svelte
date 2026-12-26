<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { GraphQLSchemaSummary } from '../../lib/types';

  interface Props {
    schema: GraphQLSchemaSummary;
    onInsertField: (kind: 'query' | 'mutation', fieldName: string) => void;
    onClose: () => void;
  }

  let { schema, onInsertField, onClose }: Props = $props();
  let schemaFilter = $state('');

  const filteredTypes = $derived.by(() => {
    const list = schema.types ?? [];
    const q = schemaFilter.trim().toLowerCase();
    return q ? list.filter((t) => t.name.toLowerCase().includes(q) || t.kind.toLowerCase().includes(q)) : list;
  });
</script>

<div class="schema-box">
  <div class="pane-cap muted">
    <span>Schema ({schema.types.length} types)</span>
    <div class="row-gap-sm">
      <input
        class="ui-input mono schema-filter"
        type="text"
        aria-label="Filter GraphQL types"
        placeholder="Filter types…"
        bind:value={schemaFilter}
      />
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close schema drawer" onclick={onClose} />
    </div>
  </div>
  <div class="schema-list">
    {#if schema.queryFields.length > 0}
      <div class="schema-sec">
        <div class="schema-sec-title muted">Query ({schema.queryFields.length})</div>
        <div class="chip-wrap">
          {#each schema.queryFields as f (f)}
            <button type="button" class="schema-chip mono" onclick={() => onInsertField('query', f)}>{f}</button>
          {/each}
        </div>
      </div>
    {/if}
    {#if schema.mutationFields.length > 0}
      <div class="schema-sec">
        <div class="schema-sec-title muted">Mutation ({schema.mutationFields.length})</div>
        <div class="chip-wrap">
          {#each schema.mutationFields as f (f)}
            <button type="button" class="schema-chip mono" onclick={() => onInsertField('mutation', f)}>{f}</button>
          {/each}
        </div>
      </div>
    {/if}
    {#each filteredTypes.slice(0, 40) as t (`${t.kind}:${t.name}`)}
      <div class="schema-item mono">
        <strong>{t.name}</strong>
        <span class="muted">{t.kind}{t.fields?.length ? ` · ${t.fields.slice(0, 6).join(', ')}` : ''}</span>
      </div>
    {/each}
  </div>
</div>

<style>
  .pane-cap {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .schema-box {
    border-top: 1px solid var(--border);
  }
  .schema-list {
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .schema-filter {
    width: 120px;
    height: var(--input-h-sm);
    font-size: 0.7857rem;
    padding: 0 6px;
  }
  .schema-sec {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border);
  }
  .schema-sec-title {
    font-weight: 600;
  }
  .chip-wrap {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .schema-chip {
    border: 1px solid var(--border-strong);
    background: var(--surface);
    color: var(--text);
    border-radius: var(--radius-xs);
    padding: 2px 6px;
    font-size: 0.7143rem;
    cursor: pointer;
  }
  .schema-chip:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .schema-item {
    display: flex;
    gap: 8px;
  }
</style>
