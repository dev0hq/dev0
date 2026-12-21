<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import ERDiagramToolbar from './ERDiagramToolbar.svelte';
  import { clampScale, computeERLayout, crowFootPath, HEADER_H, oneTickPath, ROW_H } from './erLayout';
  import type { ERDiagram, ForeignKeyEdge } from '../../lib/types';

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

  function isEdgeHighlighted(edge: ForeignKeyEdge): boolean {
    if (!activeTable) return false;
    return edge.fromTable === activeTable || edge.toTable === activeTable;
  }

  function isNodeDimmed(name: string): boolean {
    if (!activeTable) return false;
    return !relatedTables.has(name);
  }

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
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      bind:this={viewportEl}
      class="er-viewport"
      class:dragging
      onwheel={handleWheel}
      onpointerdown={handlePointerDown}
      onpointermove={handlePointerMove}
      onpointerup={handlePointerUp}
      onpointercancel={handlePointerUp}
    >
      <svg class="er-svg" role="img" aria-label="Interactive entity relationship diagram">
        <defs>
          <pattern
            id="er-grid-dots"
            x={panX % (24 * scale)}
            y={panY % (24 * scale)}
            width={Math.max(10, 24 * scale)}
            height={Math.max(10, 24 * scale)}
            patternUnits="userSpaceOnUse"
          >
            <circle cx="1.5" cy="1.5" r="1" class="er-grid-dot" />
          </pattern>
        </defs>
        <rect width="100%" height="100%" fill="url(#er-grid-dots)" />

        <g transform={`translate(${panX}, ${panY}) scale(${scale})`}>
          <g class="er-edges-layer">
            {#each layout.edges as el (el.key)}
              {@const active = isEdgeHighlighted(el.edge)}
              {@const dim = Boolean(activeTable) && !active}
              <g class="er-edge" class:active class:dim>
                <title>{el.edge.fromTable}.{el.edge.fromColumn} → {el.edge.toTable}.{el.edge.toColumn}</title>
                <path d={el.path} class="er-edge-line" />
                <path d={crowFootPath(el.x1, el.y1, el.dir1)} class="er-edge-mark" />
                <path d={oneTickPath(el.x2, el.y2, el.dir2)} class="er-edge-mark" />
              </g>
            {/each}
          </g>

          <g class="er-nodes-layer">
            {#each layout.nodes as node (node.table.name)}
              {@const name = node.table.name}
              {@const selected = selectedTable === name}
              {@const related = Boolean(activeTable) && relatedTables.has(name)}
              {@const dim = isNodeDimmed(name)}
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <g
                class="er-node"
                class:selected
                class:related
                class:dim
                transform={`translate(${node.x}, ${node.y})`}
                onpointerenter={() => (hoveredTable = name)}
                onpointerleave={() => {
                  if (hoveredTable === name) hoveredTable = '';
                }}
                onclick={() => handleNodeClick(name)}
                ondblclick={() => onSelectTable?.(name)}
              >
                <rect width={node.w} height={node.h} rx="5" ry="5" class="er-card-bg" />
                <path
                  d={`M 0 5 Q 0 0 5 0 L ${node.w - 5} 0 Q ${node.w} 0 ${node.w} 5 L ${node.w} ${HEADER_H} L 0 ${HEADER_H} Z`}
                  class="er-card-head"
                />
                <line x1="0" y1={HEADER_H} x2={node.w} y2={HEADER_H} class="er-card-divider" />
                <text x="10" y={HEADER_H / 2 + 4} class="er-card-title">{name}</text>
                {#if node.table.columns.length === 0}
                  <text x="10" y={HEADER_H + 15} class="er-col-empty">No columns</text>
                {:else}
                  {#each node.table.columns as col, ci (col.name)}
                    {@const cy = HEADER_H + ci * ROW_H + 15}
                    {@const isFK = node.fkCols.has(col.name)}
                    <text x="10" y={cy} class="er-col-name" class:is-pk={col.primaryKey} class:is-fk={isFK}>
                      {col.primaryKey ? 'PK ' : isFK ? 'FK ' : ''}{col.name}
                    </text>
                    <text x={node.w - 10} y={cy} text-anchor="end" class="er-col-type">
                      {col.type || '—'}
                    </text>
                  {/each}
                {/if}
              </g>
            {/each}
          </g>
        </g>
      </svg>
      <div class="er-hint mono muted">Drag to pan · Wheel to zoom · Click to highlight · Double-click to open</div>
    </div>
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
  .er-viewport {
    position: relative;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
    cursor: grab;
    user-select: none;
    touch-action: none;
  }
  .er-viewport.dragging {
    cursor: grabbing;
  }
  .er-svg {
    display: block;
    width: 100%;
    height: 100%;
  }
  .er-grid-dot {
    fill: var(--border-strong);
    opacity: 0.55;
  }
  .er-edge {
    transition: opacity 140ms var(--ease-out);
  }
  .er-edge.dim {
    opacity: 0.16;
  }
  .er-edge-line,
  .er-edge-mark {
    fill: none;
    stroke: var(--border-strong);
    stroke-width: 1.5;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .er-edge.active .er-edge-line,
  .er-edge.active .er-edge-mark {
    stroke: var(--accent);
    stroke-width: 2;
  }
  .er-node {
    cursor: pointer;
    transition: opacity 140ms var(--ease-out);
  }
  .er-node.dim {
    opacity: 0.28;
  }
  .er-card-bg {
    fill: var(--surface);
    stroke: var(--border-strong);
    stroke-width: 1;
  }
  .er-node.related .er-card-bg {
    stroke: var(--accent-border);
    stroke-width: 1.5;
  }
  .er-node.selected .er-card-bg {
    stroke: var(--accent);
    stroke-width: 2;
  }
  .er-card-head {
    fill: var(--surface-2);
  }
  .er-card-divider {
    stroke: var(--border);
    stroke-width: 1;
  }
  .er-card-title {
    fill: var(--text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .er-col-name {
    fill: var(--text-2);
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  .er-col-name.is-pk {
    fill: var(--accent);
    font-weight: 600;
  }
  .er-col-name.is-fk {
    fill: var(--teal);
  }
  .er-col-type {
    fill: var(--muted);
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  .er-col-empty {
    fill: var(--muted);
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    font-style: italic;
  }
  .er-hint {
    position: absolute;
    right: 10px;
    bottom: 8px;
    font-size: 0.7857rem;
    padding: 2px 7px;
    background: var(--bg-ctx);
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    pointer-events: none;
  }
</style>
