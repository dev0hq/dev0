<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { ERDiagram, ERTable, ForeignKeyEdge } from '../../lib/types';

  interface Props {
    diagram: ERDiagram | null;
    loading?: boolean;
    onRefresh?: () => void;
    onSelectTable?: (tableName: string) => void;
    onCopyMermaid?: (mermaid: string) => void;
  }

  let { diagram, loading = false, onRefresh, onSelectTable, onCopyMermaid }: Props = $props();

  const HEADER_H = 32;
  const ROW_H = 22;
  const PAD_BOTTOM = 6;
  const GAP_X = 76;
  const GAP_Y = 44;
  const MARGIN = 40;
  const MIN_SCALE = 0.2;
  const MAX_SCALE = 3;

  interface NodeLayout {
    table: ERTable;
    x: number;
    y: number;
    w: number;
    h: number;
    colY: Map<string, number>;
    fkCols: Set<string>;
  }

  interface EdgeLayout {
    key: string;
    edge: ForeignKeyEdge;
    path: string;
    x1: number;
    y1: number;
    x2: number;
    y2: number;
    dir1: -1 | 1;
    dir2: -1 | 1;
    selfRef: boolean;
  }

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

  const layout = $derived.by(() => {
    const tables = diagram?.tables ?? [];
    const edges = diagram?.edges ?? [];
    if (tables.length === 0) {
      return { nodes: [] as NodeLayout[], edges: [] as EdgeLayout[], width: 0, height: 0 };
    }

    const tableNames = new Set(tables.map((t) => t.name));
    const fkByTable = new Map<string, Set<string>>();
    const outRefs = new Map<string, string[]>();
    const degree = new Map<string, number>();
    for (const t of tables) {
      fkByTable.set(t.name, new Set());
      outRefs.set(t.name, []);
      degree.set(t.name, 0);
    }
    for (const e of edges) {
      if (tableNames.has(e.fromTable)) {
        fkByTable.get(e.fromTable)?.add(e.fromColumn);
        degree.set(e.fromTable, (degree.get(e.fromTable) ?? 0) + 1);
      }
      if (tableNames.has(e.toTable)) {
        degree.set(e.toTable, (degree.get(e.toTable) ?? 0) + 1);
      }
      if (tableNames.has(e.fromTable) && tableNames.has(e.toTable) && e.fromTable !== e.toTable) {
        outRefs.get(e.fromTable)?.push(e.toTable);
      }
    }

    // Cycle-safe FK depth tiering so referenced parent tables float toward top rows.
    const tierMemo = new Map<string, number>();
    const visiting = new Set<string>();
    function calcTier(name: string): number {
      const cached = tierMemo.get(name);
      if (cached !== undefined) return cached;
      if (visiting.has(name)) return 0;
      visiting.add(name);
      let maxChild = -1;
      for (const target of outRefs.get(name) ?? []) {
        const t = calcTier(target);
        if (t > maxChild) maxChild = t;
      }
      visiting.delete(name);
      const tier = maxChild + 1;
      tierMemo.set(name, tier);
      return tier;
    }

    const sorted = [...tables].sort((a, b) => {
      const ta = calcTier(a.name);
      const tb = calcTier(b.name);
      if (ta !== tb) return ta - tb;
      const da = degree.get(a.name) ?? 0;
      const db = degree.get(b.name) ?? 0;
      if (da !== db) return db - da;
      return a.name.localeCompare(b.name);
    });

    const colsPerRow = Math.max(1, Math.min(4, Math.ceil(Math.sqrt(sorted.length))));
    const nodes: NodeLayout[] = [];
    const nodeMap = new Map<string, NodeLayout>();

    let cursorX = MARGIN;
    let cursorY = MARGIN;
    let rowMaxH = 0;
    let maxRight = 0;

    sorted.forEach((tbl, idx) => {
      if (idx > 0 && idx % colsPerRow === 0) {
        cursorX = MARGIN;
        cursorY += rowMaxH + GAP_Y;
        rowMaxH = 0;
      }
      let maxChars = tbl.name.length + 4;
      for (const c of tbl.columns) {
        const len = c.name.length + (c.type?.length ?? 0) + (c.primaryKey ? 5 : 2);
        if (len > maxChars) maxChars = len;
      }
      const w = Math.max(210, Math.min(290, Math.round(maxChars * 7.2 + 44)));
      const h = HEADER_H + Math.max(1, tbl.columns.length) * ROW_H + PAD_BOTTOM;
      const colY = new Map<string, number>();
      tbl.columns.forEach((c, ci) => {
        colY.set(c.name, cursorY + HEADER_H + ci * ROW_H + ROW_H / 2);
      });
      const layoutNode: NodeLayout = {
        table: tbl,
        x: cursorX,
        y: cursorY,
        w,
        h,
        colY,
        fkCols: fkByTable.get(tbl.name) ?? new Set(),
      };
      nodes.push(layoutNode);
      nodeMap.set(tbl.name, layoutNode);
      cursorX += w + GAP_X;
      if (h > rowMaxH) rowMaxH = h;
      if (cursorX - GAP_X > maxRight) maxRight = cursorX - GAP_X;
    });

    const totalW = maxRight + MARGIN;
    const totalH = cursorY + rowMaxH + MARGIN;

    const edgeLayouts: EdgeLayout[] = [];
    edges.forEach((edge, idx) => {
      const from = nodeMap.get(edge.fromTable);
      const to = nodeMap.get(edge.toTable);
      if (!from || !to) return;
      const y1 = from.colY.get(edge.fromColumn) ?? from.y + HEADER_H / 2;
      const y2 = to.colY.get(edge.toColumn) ?? to.y + HEADER_H / 2;
      const key = `${edge.fromTable}.${edge.fromColumn}->${edge.toTable}.${edge.toColumn}:${idx}`;

      if (from.table.name === to.table.name) {
        const x1 = from.x + from.w;
        const x2 = to.x + to.w;
        const loopX = x1 + 36;
        const path = `M ${x1} ${y1} C ${loopX} ${y1}, ${loopX} ${y2}, ${x2} ${y2}`;
        edgeLayouts.push({ key, edge, path, x1, y1, x2, y2, dir1: 1, dir2: 1, selfRef: true });
        return;
      }

      const fromCenter = from.x + from.w / 2;
      const toCenter = to.x + to.w / 2;
      let x1: number;
      let x2: number;
      let dir1: -1 | 1;
      let dir2: -1 | 1;
      let path: string;

      if (Math.abs(fromCenter - toCenter) < Math.min(from.w, to.w) * 0.45) {
        // Same visual column: route around right outer gutter cleanly.
        x1 = from.x + from.w;
        x2 = to.x + to.w;
        dir1 = 1;
        dir2 = 1;
        const bend = Math.max(42, Math.min(96, Math.abs(y2 - y1) * 0.25 + 32));
        path = `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 + bend} ${y2}, ${x2} ${y2}`;
      } else if (fromCenter < toCenter) {
        x1 = from.x + from.w;
        x2 = to.x;
        dir1 = 1;
        dir2 = -1;
        const dx = Math.max(38, Math.abs(x2 - x1) * 0.5);
        path = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
      } else {
        x1 = from.x;
        x2 = to.x + to.w;
        dir1 = -1;
        dir2 = 1;
        const dx = Math.max(38, Math.abs(x2 - x1) * 0.5);
        path = `M ${x1} ${y1} C ${x1 - dx} ${y1}, ${x2 + dx} ${y2}, ${x2} ${y2}`;
      }

      edgeLayouts.push({ key, edge, path, x1, y1, x2, y2, dir1, dir2, selfRef: false });
    });

    return { nodes, edges: edgeLayouts, width: totalW, height: totalH };
  });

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

  function clampScale(next: number): number {
    return Math.max(MIN_SCALE, Math.min(MAX_SCALE, next));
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
    const factor = e.deltaY < 0 ? 1.12 : 0.89;
    zoomBy(factor, e.clientX - rect.left, e.clientY - rect.top);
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

  function crowFootPath(x: number, y: number, dir: -1 | 1): string {
    const tipX = x;
    const backX = x + dir * 9;
    return `M ${backX} ${y - 4.5} L ${tipX} ${y} L ${backX} ${y + 4.5}`;
  }

  function oneTickPath(x: number, y: number, dir: -1 | 1): string {
    const tx = x + dir * 7;
    return `M ${tx} ${y - 4.5} L ${tx} ${y + 4.5}`;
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
        disabled={!diagram || diagram.tables.length === 0}
        onclick={() => zoomBy(0.84)}
      />
      <UiButton
        variant="ghost"
        size="sm"
        title="Reset zoom to 100%"
        disabled={!diagram || diagram.tables.length === 0}
        onclick={resetView}
      >
        <span class="mono er-zoom-pct">{Math.round(scale * 100)}%</span>
      </UiButton>
      <UiButton
        variant="icon"
        size="sm"
        icon="plus"
        title="Zoom in"
        ariaLabel="Zoom in"
        disabled={!diagram || diagram.tables.length === 0}
        onclick={() => zoomBy(1.18)}
      />
      <UiButton
        size="sm"
        icon="maximize"
        title="Fit diagram to view"
        disabled={!diagram || diagram.tables.length === 0}
        onclick={fitToView}
      >
        Fit
      </UiButton>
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
          <!-- Edges behind nodes -->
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

          <!-- Table cards -->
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
