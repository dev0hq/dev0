<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { ERDiagram } from '../../lib/types';

  interface Props {
    diagram: ERDiagram | null;
    selectedTable: string;
    scale: number;
    loading: boolean;
    onZoomOut: () => void;
    onResetView: () => void;
    onZoomIn: () => void;
    onFit: () => void;
    onCopyMermaid?: (mermaid: string) => void;
    onRefresh?: () => void;
  }

  let {
    diagram,
    selectedTable,
    scale,
    loading,
    onZoomOut,
    onResetView,
    onZoomIn,
    onFit,
    onCopyMermaid,
    onRefresh,
  }: Props = $props();

  const isEmpty = $derived(!diagram || diagram.tables.length === 0);
</script>

<div class="er-toolbar">
  <div class="row-gap-sm min-w-0">
    <span class="er-meta mono muted">
      {#if diagram}
        {diagram.tables.length} tables · {diagram.edges.length} FKs
      {:else}
        ER Diagram
      {/if}
    </span>
    {#if selectedTable}
      <span class="er-sel mono">{selectedTable}</span>
    {/if}
  </div>
  <div class="row-gap-sm">
    <UiButton
      variant="icon"
      size="sm"
      icon="minus"
      title="Zoom out"
      ariaLabel="Zoom out"
      disabled={isEmpty}
      onclick={onZoomOut}
    />
    <UiButton variant="ghost" size="sm" title="Reset zoom to 100%" disabled={isEmpty} onclick={onResetView}>
      <span class="mono er-zoom-pct">{Math.round(scale * 100)}%</span>
    </UiButton>
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title="Zoom in"
      ariaLabel="Zoom in"
      disabled={isEmpty}
      onclick={onZoomIn}
    />
    <UiButton size="sm" icon="maximize" title="Fit diagram to view" disabled={isEmpty} onclick={onFit}>Fit</UiButton>
    {#if onCopyMermaid && diagram?.mermaid}
      <UiButton size="sm" icon="copy" onclick={() => onCopyMermaid?.(diagram.mermaid)}>Mermaid</UiButton>
    {/if}
    {#if onRefresh}
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        title="Refresh ER diagram"
        ariaLabel="Refresh ER diagram"
        disabled={loading}
        onclick={onRefresh}
      />
    {/if}
  </div>
</div>

<style>
  .er-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .er-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .er-sel {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--accent);
    background: var(--accent-bg);
    border: 1px solid var(--accent-border);
    border-radius: var(--radius-xs);
    padding: 1px 6px;
  }
  .er-zoom-pct {
    font-size: 0.7857rem;
    min-width: 36px;
    text-align: center;
  }
</style>
