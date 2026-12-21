<script lang="ts">
  import { UiEmptyState } from '../../components/ui';
  import type { ColumnInfo } from '../../lib/types';

  interface Props {
    activeTable: string;
    tableCols: ColumnInfo[];
  }

  let { activeTable, tableCols }: Props = $props();
</script>

<div class="grid-scroll">
  {#if !activeTable || tableCols.length === 0}
    <UiEmptyState
      centered
      icon="layers"
      title="No table selected"
      description="Select a table from the sidebar to inspect its columns and constraints."
    />
  {:else}
    <table class="schema-table">
      <thead>
        <tr>
          <th>Column</th>
          <th>Type</th>
          <th>Nullable</th>
          <th>PK</th>
          <th>Default</th>
        </tr>
      </thead>
      <tbody>
        {#each tableCols as col (col.name)}
          <tr>
            <td class="mono">{col.name}</td>
            <td class="mono muted">{col.type}</td>
            <td>{col.nullable ? 'yes' : 'no'}</td>
            <td>
              {#if col.primaryKey}<span class="pk-tag mono">PK</span>{:else}<span class="muted">—</span>{/if}
            </td>
            <td class="mono muted">{col.default ?? '—'}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</div>

<style>
  .grid-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .grid-scroll thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg-ctx);
    padding: 7px 12px;
    white-space: nowrap;
  }
  .schema-table td {
    padding: 5px 12px;
  }
  .pk-tag {
    color: var(--accent);
    font-size: 0.7857rem;
    font-weight: 600;
  }
</style>
