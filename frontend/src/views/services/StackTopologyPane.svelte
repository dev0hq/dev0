<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { servicesApi } from '../../modules/services/api';
  import type { StackTopologyV7, TopologyConflict } from '../../lib/types';
  import { buildSparklineSummary, formatSparklineTitle } from './topologySparkline';
  import {
    buildColumns,
    buildConflictMap,
    computeEdgeGeoms,
    formatShortTime,
    groupOfKind,
    kindLabel,
    nodeStatusTone,
    TOPOLOGY_FILTERS,
    type EdgeGeom,
    type KindFilter,
  } from './stackTopologyHelpers';
  import './stackTopology.css';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();

  let topology = $state.raw<StackTopologyV7 | null>(null);
  let loading = $state(false);
  let errMsg = $state('');
  let kindFilter = $state<KindFilter>('all');
  let selectedId = $state('');
  let graphEl = $state<HTMLDivElement | null>(null);
  let svgSize = $state({ w: 0, h: 0 });
  let edgeGeoms = $state.raw<EdgeGeom[]>([]);
  const nodeEls = new Map<string, HTMLButtonElement>();
  let rafHandle = 0;

  const allNodes = $derived(topology?.nodes ?? []);
  const allEdges = $derived(topology?.edges ?? []);
  const conflicts = $derived(topology?.conflicts ?? []);
  const sparklines = $derived(topology?.sparklines ?? {});
  const windowSec = $derived(topology?.windowSec || 60);
  const worktreeCount = $derived(topology?.worktreeCount ?? 0);
  const conflictMap = $derived(buildConflictMap(conflicts));
  const visibleNodes = $derived(
    kindFilter === 'all' ? allNodes : allNodes.filter((n) => groupOfKind(n.kind) === kindFilter),
  );
  const visibleIds = $derived(new Set(visibleNodes.map((n) => n.id)));
  const columns = $derived(buildColumns(visibleNodes));
  const selectedNode = $derived(selectedId ? (allNodes.find((n) => n.id === selectedId) ?? null) : null);
  const selectedEdges = $derived(
    selectedId ? allEdges.filter((e) => e.from === selectedId || e.to === selectedId) : [],
  );
  const selectedConflicts = $derived(selectedId ? conflicts.filter((c) => (c.nodes ?? []).includes(selectedId)) : []);

  function filterCount(id: KindFilter): number {
    return id === 'all' ? allNodes.length : allNodes.filter((n) => groupOfKind(n.kind) === id).length;
  }

  function registerNodeEl(node: HTMLButtonElement, id: string) {
    nodeEls.set(id, node);
    scheduleEdges();
    return {
      update(nextId: string) {
        if (nextId !== id) {
          nodeEls.delete(id);
          id = nextId;
          nodeEls.set(id, node);
          scheduleEdges();
        }
      },
      destroy() {
        nodeEls.delete(id);
        scheduleEdges();
      },
    };
  }

  function scheduleEdges() {
    if (typeof requestAnimationFrame === 'undefined') return;
    cancelAnimationFrame(rafHandle);
    rafHandle = requestAnimationFrame(() => {
      if (!graphEl) {
        edgeGeoms = [];
        return;
      }
      const next = computeEdgeGeoms(graphEl, nodeEls, allEdges, visibleIds, conflictMap, selectedId);
      svgSize = { w: next.w, h: next.h };
      edgeGeoms = next.geoms;
    });
  }

  async function refresh() {
    loading = true;
    errMsg = '';
    try {
      const next = await servicesApi.getStackTopologySparklines();
      topology = next;
      if (selectedId && !next.nodes.some((n) => n.id === selectedId)) selectedId = '';
      await tick();
      scheduleEdges();
    } catch (err) {
      errMsg = String(err);
      onLog('services', 'err', `Failed to load stack topology: ${errMsg}`);
    } finally {
      loading = false;
    }
  }

  function selectConflict(c: TopologyConflict) {
    const first = c.nodes?.find((id) => allNodes.some((n) => n.id === id));
    if (!first) return;
    kindFilter = 'all';
    selectedId = first;
    scheduleEdges();
  }

  function nodeLabel(id: string): string {
    return allNodes.find((n) => n.id === id)?.label ?? id;
  }

  $effect(() => {
    void kindFilter;
    void selectedId;
    void visibleNodes;
    void tick().then(() => scheduleEdges());
  });

  onMount(() => {
    void servicesApi.startTopologySampler();
    void refresh();
    const pollTimer = setInterval(() => {
      if (!loading) void refresh();
    }, 5000);
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => scheduleEdges()) : null;
    if (ro && graphEl) ro.observe(graphEl);
    const onResize = () => scheduleEdges();
    window.addEventListener('resize', onResize);
    return () => {
      clearInterval(pollTimer);
      cancelAnimationFrame(rafHandle);
      ro?.disconnect();
      window.removeEventListener('resize', onResize);
      void servicesApi.stopTopologySampler();
    };
  });
</script>

<div class="topo-root">
  <div class="topo-bar">
    <div class="topo-filters" role="group" aria-label="Filter topology nodes by layer">
      {#each TOPOLOGY_FILTERS as opt (opt.id)}
        <button
          type="button"
          class="topo-chip"
          class:active={kindFilter === opt.id}
          aria-pressed={kindFilter === opt.id}
          onclick={() => (kindFilter = opt.id)}
        >
          <span>{opt.label}</span>
          <span class="mono muted">{filterCount(opt.id)}</span>
        </button>
      {/each}
    </div>
    <div class="topo-meta">
      <span class="mono muted">{allNodes.length} nodes · {allEdges.length} edges</span>
      {#if worktreeCount > 0}
        <span class="badge off mono">{worktreeCount} wt</span>
      {/if}
      {#if conflicts.length > 0}
        <span class="badge err">{conflicts.length} conflict{conflicts.length === 1 ? '' : 's'}</span>
      {/if}
      {#if topology?.generatedAt}
        <span class="mono muted">{formatShortTime(topology.generatedAt)}</span>
      {/if}
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} disabled={loading} onclick={() => void refresh()}>
        Refresh
      </UiButton>
    </div>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="truncate">{errMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => void refresh()}>Retry</UiButton>
    </div>
  {/if}

  {#if conflicts.length > 0}
    <div class="topo-conflicts" role="region" aria-label="Topology conflicts">
      {#each conflicts as c, i (`${c.kind}:${c.resource}:${i}`)}
        <button
          type="button"
          class="topo-conflict-row"
          class:err={c.severity === 'error'}
          onclick={() => selectConflict(c)}
        >
          <Icon name="alert-triangle" size={13} />
          <span class="mono">{c.resource}</span>
          <span class="truncate">{c.message}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if !loading && allNodes.length === 0}
    <UiEmptyState
      icon="layers"
      title="No topology nodes discovered"
      description="Start services, configure sites, or connect databases to visualize the stack graph."
      centered={true}
    >
      {#snippet action()}
        <UiButton size="sm" variant="primary" icon="refresh" onclick={() => void refresh()}>Refresh topology</UiButton>
      {/snippet}
    </UiEmptyState>
  {:else if visibleNodes.length === 0}
    <UiEmptyState
      icon="filter"
      title="No nodes in this layer"
      description="Choose another layer filter or show all nodes."
      centered={true}
    >
      {#snippet action()}
        <UiButton size="sm" onclick={() => (kindFilter = 'all')}>Show all layers</UiButton>
      {/snippet}
    </UiEmptyState>
  {:else}
    <div class="topo-canvas-wrap" bind:this={graphEl} onscroll={scheduleEdges}>
      {#if svgSize.w > 0 && svgSize.h > 0}
        <svg class="topo-edges" width={svgSize.w} height={svgSize.h} aria-hidden="true">
          {#each edgeGeoms as g (g.id)}
            <path
              d={g.d}
              fill="none"
              stroke={g.stroke}
              stroke-width={g.focus ? 2 : 1.25}
              stroke-dasharray={g.dashed ? '4 4' : undefined}
              opacity={g.dim ? 0.16 : g.focus ? 1 : 0.65}
            />
          {/each}
        </svg>
      {/if}
      <div class="topo-grid">
        {#each columns as col (col.id)}
          <section class="topo-col" aria-label={col.title}>
            <header class="topo-col-head">
              <span>{col.title}</span>
              <span class="mono muted">{col.nodes.length}</span>
            </header>
            <div class="topo-col-list">
              {#if col.nodes.length === 0}
                <div class="topo-col-empty muted">Empty</div>
              {:else}
                {#each col.nodes as node (node.id)}
                  {@const cSev = conflictMap.get(node.id)}
                  {@const isWorktree = node.kind === 'worktree'}
                  {@const spark = buildSparklineSummary(sparklines[node.id]?.samples, {
                    width: 84,
                    height: 18,
                    pad: 2,
                  })}
                  <button
                    type="button"
                    class="topo-node"
                    class:is-worktree={isWorktree}
                    class:selected={selectedId === node.id}
                    class:has-conflict={Boolean(cSev)}
                    class:conflict-err={cSev === 'error'}
                    aria-pressed={selectedId === node.id}
                    use:registerNodeEl={node.id}
                    onclick={() => (selectedId = selectedId === node.id ? '' : node.id)}
                  >
                    <div class="topo-node-top">
                      <UiStatusDot tone={nodeStatusTone(node.status, node.id, conflictMap)} />
                      <span class="topo-node-label truncate">{node.label}</span>
                      {#if isWorktree}
                        <span class="topo-wt-pill mono">wt</span>
                      {/if}
                      {#if cSev}
                        <span class="topo-warn-ico" class:err={cSev === 'error'} aria-label="Conflict">
                          <Icon name="alert-triangle" size={12} />
                        </span>
                      {/if}
                    </div>
                    <div class="topo-node-sub">
                      <span class="muted truncate">{node.detail || kindLabel(node.kind)}</span>
                      <span class="topo-badges mono">
                        {#if node.port}<span class="port-pill">:{node.port}</span>{/if}
                        {#if node.latencyMs}<span class="muted">{node.latencyMs}ms</span>{/if}
                      </span>
                    </div>
                    {#if spark.sampleCount > 0}
                      <div class="topo-spark-row" title={formatSparklineTitle(spark, windowSec)}>
                        <svg
                          class="topo-spark"
                          width={spark.width}
                          height={spark.height}
                          viewBox={`0 0 ${spark.width} ${spark.height}`}
                          aria-hidden="true"
                        >
                          <polyline
                            fill="none"
                            stroke={spark.hasErrors ? 'var(--red)' : 'var(--teal)'}
                            stroke-width="1.4"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                            points={spark.points}
                          />
                          {#each spark.errorDots as dot, di (`${node.id}:err:${di}`)}
                            <circle cx={dot.x} cy={dot.y} r="2" fill="var(--red)" />
                          {/each}
                        </svg>
                        <span class="topo-spark-stat mono" class:err={spark.hasErrors}>
                          {#if spark.hasErrors}
                            {spark.totalErrors}e
                          {:else}
                            p{spark.peakLatencyMs}ms
                          {/if}
                        </span>
                      </div>
                    {/if}
                  </button>
                {/each}
              {/if}
            </div>
          </section>
        {/each}
      </div>
    </div>
  {/if}

  {#if selectedNode}
    {@const selTone = nodeStatusTone(selectedNode.status, selectedNode.id, conflictMap)}
    {@const selSpark = buildSparklineSummary(sparklines[selectedNode.id]?.samples, {
      width: 180,
      height: 28,
      pad: 2,
    })}
    <aside class="topo-inspector" aria-label="Selected node details">
      <div class="topo-ins-head">
        <div class="row-gap">
          <UiStatusDot tone={selTone} />
          <strong class="truncate">{selectedNode.label}</strong>
          <span class="badge off">{kindLabel(selectedNode.kind)}</span>
          <span class="badge {selTone}">{selectedNode.status}</span>
        </div>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close inspector" onclick={() => (selectedId = '')} />
      </div>
      {#if selSpark.sampleCount > 0}
        <div class="topo-ins-spark">
          <svg
            class="topo-spark-lg"
            width={selSpark.width}
            height={selSpark.height}
            viewBox={`0 0 ${selSpark.width} ${selSpark.height}`}
            aria-label={formatSparklineTitle(selSpark, windowSec)}
          >
            <polyline
              fill="none"
              stroke={selSpark.hasErrors ? 'var(--red)' : 'var(--teal)'}
              stroke-width="1.6"
              stroke-linecap="round"
              stroke-linejoin="round"
              points={selSpark.points}
            />
            {#each selSpark.errorDots as dot, di (`sel:err:${di}`)}
              <circle cx={dot.x} cy={dot.y} r="2.2" fill="var(--red)" />
            {/each}
          </svg>
          <span class="mono muted topo-spark-meta">
            {windowSec}s · avg {selSpark.avgLatencyMs}ms · peak {selSpark.peakLatencyMs}ms · last {selSpark.latestLatencyMs}ms
          </span>
          {#if selSpark.totalErrors > 0}
            <span class="badge err mono">{selSpark.totalErrors} err</span>
          {/if}
        </div>
      {/if}
      <div class="topo-ins-grid">
        <div class="kv-row"><span class="muted">ID</span><span class="mono truncate">{selectedNode.id}</span></div>
        <div class="kv-row">
          <span class="muted">Port</span><span class="mono">{selectedNode.port ? `:${selectedNode.port}` : '—'}</span>
        </div>
        <div class="kv-row">
          <span class="muted">Latency</span>
          <span class="mono">{selectedNode.latencyMs ? `${selectedNode.latencyMs} ms` : '—'}</span>
        </div>
        {#if selectedNode.detail}
          <div class="kv-row">
            <span class="muted">Detail</span><span class="mono truncate">{selectedNode.detail}</span>
          </div>
        {/if}
        {#each Object.entries(selectedNode.meta ?? {}) as [k, v] (k)}
          <div class="kv-row"><span class="muted">{k}</span><span class="mono truncate">{v}</span></div>
        {/each}
      </div>
      {#if selectedEdges.length > 0}
        <div class="topo-ins-links">
          {#each selectedEdges as e (e.id)}
            {@const targetId = e.from === selectedNode.id ? e.to : e.from}
            <button type="button" class="topo-link-chip" onclick={() => (selectedId = targetId)}>
              <span class="muted">{e.from === selectedNode.id ? '→' : '←'}</span>
              <span class="mono">{nodeLabel(targetId)}</span>
              {#if e.label}<span class="muted">({e.label})</span>{/if}
            </button>
          {/each}
        </div>
      {/if}
      {#if selectedConflicts.length > 0}
        <div class="topo-ins-conflicts">
          {#each selectedConflicts as c, i (`${c.kind}:${i}`)}
            <div class="topo-ins-conflict mono">{c.severity}: {c.message}</div>
          {/each}
        </div>
      {/if}
    </aside>
  {/if}
</div>
