<script lang="ts">
  import { UiSelect, type UiSelectItem } from '../../components/ui';
  import { computeRowSelectionStats, formatStatNum } from './dbGridStats';

  interface Props {
    columns: string[];
    rows: unknown[][];
    selectedIndices: number[];
  }

  let { columns, rows, selectedIndices }: Props = $props();

  let statColIdx = $state<number | null>(null);
  const effectiveColIdx = $derived(statColIdx !== null && statColIdx < columns.length ? statColIdx : null);
  const stats = $derived(
    selectedIndices.length > 0 ? computeRowSelectionStats(rows, selectedIndices, effectiveColIdx) : null,
  );
  const colItems = $derived<UiSelectItem[]>([
    { value: '', label: 'All cells' },
    ...columns.map((col, i) => ({ value: String(i), label: col })),
  ]);
</script>

{#if stats}
  <div class="sel-stats-strip mono" role="status" aria-live="polite">
    <span class="sel-stats-lead">{selectedIndices.length} row{selectedIndices.length === 1 ? '' : 's'}</span>
    <UiSelect
      compact
      mono
      ariaLabel="Selection stats column"
      items={colItems}
      value={effectiveColIdx === null ? '' : String(effectiveColIdx)}
      onValueChange={(v) => {
        statColIdx = v === '' ? null : Number(v);
      }}
      className="sel-stats-col"
    />
    <span>cells: {stats.count}</span>
    <span>null: {stats.nullCount}</span>
    <span>distinct: {stats.distinctCount}</span>
    {#if stats.numericCount > 0}
      <span>sum: {formatStatNum(stats.sum)}</span>
      <span>avg: {formatStatNum(stats.avg)}</span>
      <span>min: {formatStatNum(stats.min)}</span>
      <span>max: {formatStatNum(stats.max)}</span>
    {/if}
  </div>
{/if}

<style>
  .sel-stats-strip {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    padding: 4px 10px;
    font-size: 0.7857rem;
    color: var(--muted);
    background: var(--surface);
    border-top: 1px solid var(--border);
    flex: none;
  }
  .sel-stats-lead {
    color: var(--text-2);
    font-weight: 600;
  }
  :global(.sel-stats-col) {
    min-width: 110px;
    max-width: 180px;
  }
</style>
