<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';

  export interface ShardMonLine {
    seq: number;
    ts: string;
    line: string;
  }

  interface Props {
    monitoring: boolean;
    lines: ShardMonLine[];
    maxLines: number;
    onClear: () => void;
  }

  let { monitoring, lines, maxLines, onClear }: Props = $props();
</script>

<div class="snap-mon">
  <div class="snap-mon-head">
    <UiStatusDot tone={monitoring ? 'ok' : 'off'} label="Shard MONITOR" />
    <span class="mono muted">{lines.length}/{maxLines}</span>
    <UiButton size="sm" variant="ghost" disabled={lines.length === 0} onclick={onClear}>Clear</UiButton>
  </div>
  {#if lines.length > 0}
    <div class="snap-mon-feed mono">
      {#each lines as item (item.seq)}
        <div class="snap-mon-row">
          <span class="muted">{item.ts}</span>
          <span class="snap-mon-cmd">{item.line}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .snap-mon {
    display: flex;
    flex-direction: column;
    max-height: 160px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .snap-mon-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .snap-mon-feed {
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .snap-mon-row {
    display: flex;
    gap: 8px;
    padding: 2px 10px;
    border-bottom: 1px solid var(--border);
  }
  .snap-mon-cmd {
    overflow-wrap: anywhere;
    min-width: 0;
  }
</style>
