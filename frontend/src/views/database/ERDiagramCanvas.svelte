<script lang="ts">
  import { computeERLayout, crowFootPath, HEADER_H, oneTickPath, ROW_H } from './erLayout';
  import type { ForeignKeyEdge } from '../../lib/types';

  interface Props {
    viewportEl?: HTMLDivElement;
    layout: ReturnType<typeof computeERLayout>;
    panX: number;
    panY: number;
    scale: number;
    dragging: boolean;
    activeTable: string;
    selectedTable: string;
    relatedTables: Set<string>;
    onWheel: (e: WheelEvent) => void;
    onPointerDown: (e: PointerEvent) => void;
    onPointerMove: (e: PointerEvent) => void;
    onPointerUp: (e: PointerEvent) => void;
    onHoverTable: (name: string) => void;
    onLeaveTable: (name: string) => void;
    onNodeClick: (name: string) => void;
    onSelectTable?: (name: string) => void;
  }

  let {
    viewportEl = $bindable(),
    layout,
    panX,
    panY,
    scale,
    dragging,
    activeTable,
    selectedTable,
    relatedTables,
    onWheel,
    onPointerDown,
    onPointerMove,
    onPointerUp,
    onHoverTable,
    onLeaveTable,
    onNodeClick,
    onSelectTable,
  }: Props = $props();

  function isEdgeHighlighted(edge: ForeignKeyEdge): boolean {
    if (!activeTable) return false;
    return edge.fromTable === activeTable || edge.toTable === activeTable;
  }

  function isNodeDimmed(name: string): boolean {
    if (!activeTable) return false;
    return !relatedTables.has(name);
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  bind:this={viewportEl}
  class={['er-viewport', { dragging: Boolean(dragging) }]}
  onwheel={onWheel}
  onpointerdown={onPointerDown}
  onpointermove={onPointerMove}
  onpointerup={onPointerUp}
  onpointercancel={onPointerUp}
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
          {const active = $derived(isEdgeHighlighted(el.edge))}
          {const dim = $derived(Boolean(activeTable) && !active)}
          <g class={['er-edge', { active: Boolean(active), dim: Boolean(dim) }]}>
            <title>{el.edge.fromTable}.{el.edge.fromColumn} → {el.edge.toTable}.{el.edge.toColumn}</title>
            <path d={el.path} class="er-edge-line" />
            <path d={crowFootPath(el.x1, el.y1, el.dir1)} class="er-edge-mark" />
            <path d={oneTickPath(el.x2, el.y2, el.dir2)} class="er-edge-mark" />
          </g>
        {/each}
      </g>

      <g class="er-nodes-layer">
        {#each layout.nodes as node (node.table.name)}
          {const name = $derived(node.table.name)}
          {const selected = $derived(selectedTable === name)}
          {const related = $derived(Boolean(activeTable) && relatedTables.has(name))}
          {const dim = $derived(isNodeDimmed(name))}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <g
            class={['er-node', { selected: Boolean(selected), related: Boolean(related), dim: Boolean(dim) }]}
            transform={`translate(${node.x}, ${node.y})`}
            onpointerenter={() => onHoverTable(name)}
            onpointerleave={() => onLeaveTable(name)}
            onclick={() => onNodeClick(name)}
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
                {const cy = $derived(HEADER_H + ci * ROW_H + 15)}
                {const isFK = $derived(node.fkCols.has(col.name))}
                <text
                  x="10"
                  y={cy}
                  class={['er-col-name', { 'is-pk': Boolean(col.primaryKey), 'is-fk': Boolean(isFK) }]}
                >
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
</div>

<style>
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
</style>
