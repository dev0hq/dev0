<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import ERDiagramCanvas from './ERDiagramCanvas.svelte';
  import ERDiagramToolbar from './ERDiagramToolbar.svelte';
  import { clampScale, computeERLayout } from './erLayout';
  import type { ERDiagram } from '../../lib/types';

  interface Props {
    diagram: ERDiagram | null;
    loading?: boolean;
    onRefresh?: () => void;
    onSelectTable?: (tableName: string) => void;
    onCopyMermaid?: (mermaid: string) => void;
  }

  let { diagram, loading = false, onRefresh, onSelectTable, onCopyMermaid }: Props = $props();

  let viewportEl: HTMLDivElement | undefined = $state();
  let scale = $state(1);
  let panX = $state(0);
  let panY = $state(0);
  let dragging = $state(false);
  let dragMoved = false;
  let dragStartX = 0;
  let dragStartY = 0;
  let dragOriginX = 0;
  let dragOriginY = 0;
  let selectedTable = $state('');
  let hoveredTable = $state('');
  let lastDiagramRef: ERDiagram | null = null;

  const activeTable = $derived(hoveredTable || selectedTable);
  const layout = $derived(computeERLayout(diagram));

  const relatedTables = $derived.by(() => {
    const set = new Set<string>();
    if (!activeTable) return set;
    set.add(activeTable);
    for (const el of layout.edges) {
      if (el.edge.fromTable === activeTable || el.edge.toTable === activeTable) {
        set.add(el.edge.fromTable);
        set.add(el.edge.toTable);
      }
    }
    return set;
  });

  function fitToView() {
    if (!viewportEl || layout.width === 0 || layout.height === 0) return;
    const vw = viewportEl.clientWidth;
    const vh = viewportEl.clientHeight;
    if (vw <= 0 || vh <= 0) return;
    const s = clampScale(Math.min(vw / layout.width, vh / layout.height, 1.15) * 0.94);
    scale = s;
    panX = (vw - layout.width * s) / 2;
    panY = (vh - layout.height * s) / 2;
  }

  function resetView() {
    scale = 1;
    panX = 0;
    panY = 0;
  }

  function zoomBy(factor: number, cx?: number, cy?: number) {
    if (!viewportEl) {
      scale = clampScale(scale * factor);
      return;
    }
    const anchorX = cx ?? viewportEl.clientWidth / 2;
    const anchorY = cy ?? viewportEl.clientHeight / 2;
    const next = clampScale(scale * factor);
    const ratio = next / scale;
    panX = anchorX - (anchorX - panX) * ratio;
    panY = anchorY - (anchorY - panY) * ratio;
    scale = next;
  }

  function handleWheel(e: WheelEvent) {
    if (!viewportEl) return;
    e.preventDefault();
    const rect = viewportEl.getBoundingClientRect();
    zoomBy(e.deltaY < 0 ? 1.12 : 0.89, e.clientX - rect.left, e.clientY - rect.top);
  }

  function handlePointerDown(e: PointerEvent) {
    if (e.button !== 0) return;
    const target = e.target as HTMLElement | null;
    if (target?.closest('.er-toolbar')) return;
    dragging = true;
    dragMoved = false;
    dragStartX = e.clientX;
    dragStartY = e.clientY;
    dragOriginX = panX;
    dragOriginY = panY;
  }

  function handlePointerMove(e: PointerEvent) {
    if (!dragging) return;
    const dx = e.clientX - dragStartX;
    const dy = e.clientY - dragStartY;
    if (!dragMoved && (Math.abs(dx) > 4 || Math.abs(dy) > 4)) {
      dragMoved = true;
      (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    }
    if (!dragMoved) return;
    panX = dragOriginX + dx;
    panY = dragOriginY + dy;
  }

  function handlePointerUp(e: PointerEvent) {
    if (!dragging) return;
    dragging = false;
    if ((e.currentTarget as HTMLElement).hasPointerCapture(e.pointerId)) {
      (e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
    }
    if (!dragMoved && !(e.target as Element | null)?.closest('.er-node')) {
      selectedTable = '';
    }
  }

  function handleNodeClick(name: string) {
    if (dragMoved) return;
    selectedTable = selectedTable === name ? '' : name;
  }

  $effect(() => {
    if (diagram !== lastDiagramRef) {
      lastDiagramRef = diagram;
      selectedTable = '';
      hoveredTable = '';
      queueMicrotask(() => fitToView());
    }
  });
</script>

<div class="er-root">
  <ERDiagramToolbar
    {diagram}
    {selectedTable}
    {scale}
    {loading}
    onZoomOut={() => zoomBy(0.84)}
    onResetView={resetView}
    onZoomIn={() => zoomBy(1.18)}
    onFit={fitToView}
    {onCopyMermaid}
    {onRefresh}
  />

  {#if loading}
    <div class="er-state">
      <div class="skel er-skel"></div>
    </div>
  {:else if !diagram || diagram.tables.length === 0}
    <div class="er-state">
      <UiEmptyState
        centered
        icon="git-branch"
        title="No tables to diagram"
        description="Load schema metadata for a connected database to explore tables and foreign keys."
      >
        {#snippet action()}
          {#if onRefresh}
            <UiButton variant="primary" size="sm" icon="refresh" onclick={onRefresh}>Generate ER</UiButton>
          {/if}
        {/snippet}
      </UiEmptyState>
    </div>
  {:else}
    <ERDiagramCanvas
      bind:viewportEl
      {layout}
      {panX}
      {panY}
      {scale}
      {dragging}
      {activeTable}
      {selectedTable}
      {relatedTables}
      onWheel={handleWheel}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onHoverTable={(name) => (hoveredTable = name)}
      onLeaveTable={(name) => {
        if (hoveredTable === name) hoveredTable = '';
      }}
      onNodeClick={handleNodeClick}
      {onSelectTable}
    />
  {/if}
</div>

<style>
  .er-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
    background: var(--bg-deep);
  }
  .er-state {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
    min-height: 0;
  }
  .er-skel {
    width: 100%;
    height: 160px;
  }
</style>
