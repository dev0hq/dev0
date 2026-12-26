<script lang="ts">
  import { UiEmptyState, UiMetaRow } from '../../components/ui';
  import type { RedisSnapshotDiffResult } from './redisSnapshotApi';

  interface Props {
    diff: RedisSnapshotDiffResult | null;
  }

  let { diff }: Props = $props();
</script>

<div class="snap-body">
  {#if !diff}
    <UiEmptyState
      centered
      icon="layers"
      title="Keyspace snapshot diff"
      description="Capture or load snapshot A and snapshot B (redacted JSONL), then click Diff to inspect added, removed, and changed keys."
    />
  {:else}
    <div class="snap-summary">
      <UiMetaRow mono items={[diff.summary, diff.truncated ? 'truncated' : null]} />
    </div>
    <table class="snap-table mono">
      <thead>
        <tr>
          <th>Change</th>
          <th>Key</th>
          <th>Type</th>
          <th>Note</th>
        </tr>
      </thead>
      <tbody>
        {#each diff.entries as e (e.key + e.change)}
          <tr>
            <td><span class="badge">{e.change}</span></td>
            <td class="truncate">{e.key}</td>
            <td>{e.typeAfter || e.typeBefore || '—'}</td>
            <td>{e.note || '—'}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</div>

<style>
  .snap-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: auto;
    background: var(--bg-deep);
  }
  .snap-summary {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .snap-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.7857rem;
  }
  .snap-table th,
  .snap-table td {
    text-align: left;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
  }
  .snap-table th {
    background: var(--bg);
    color: var(--text-2);
    font-weight: 600;
    position: sticky;
    top: 0;
  }
</style>
