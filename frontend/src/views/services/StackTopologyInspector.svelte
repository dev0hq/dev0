<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { TopologyConflict, TopologyEdge, TopologyNode } from '../../lib/types';
  import { buildSparklineSummary, formatSparklineTitle } from './topologySparkline';
  import { kindLabel, nodeStatusTone } from './stackTopologyHelpers';

  interface Props {
    selectedNode: TopologyNode;
    allNodes: TopologyNode[];
    selectedEdges: TopologyEdge[];
    selectedConflicts: TopologyConflict[];
    conflictMap: Map<string, 'warn' | 'error'>;
    samples: Parameters<typeof buildSparklineSummary>[0];
    windowSec: number;
    onSelectNode: (id: string) => void;
    onClose: () => void;
  }

  let {
    selectedNode,
    allNodes,
    selectedEdges,
    selectedConflicts,
    conflictMap,
    samples,
    windowSec,
    onSelectNode,
    onClose,
  }: Props = $props();

  const selTone = $derived(nodeStatusTone(selectedNode.status, selectedNode.id, conflictMap));
  const selSpark = $derived(
    buildSparklineSummary(samples, {
      width: 180,
      height: 28,
      pad: 2,
    }),
  );

  function nodeLabel(id: string): string {
    return allNodes.find((n) => n.id === id)?.label ?? id;
  }
</script>

<aside class="topo-inspector" aria-label="Selected node details">
  <div class="topo-ins-head">
    <div class="row-gap">
      <UiStatusDot tone={selTone} />
      <strong class="truncate">{selectedNode.label}</strong>
      <span class="badge off">{kindLabel(selectedNode.kind)}</span>
      <span class="badge {selTone}">{selectedNode.status}</span>
    </div>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close inspector" onclick={onClose} />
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
        {const targetId = $derived(e.from === selectedNode.id ? e.to : e.from)}
        <button type="button" class="topo-link-chip" onclick={() => onSelectNode(targetId)}>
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
