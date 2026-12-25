import type { TopologyConflict, TopologyEdge, TopologyNode } from '../../lib/types';

export type KindFilter = 'all' | 'site' | 'worktree' | 'proxy' | 'runtime' | 'data';

export interface EdgeGeom {
  id: string;
  d: string;
  stroke: string;
  dashed: boolean;
  dim: boolean;
  focus: boolean;
}

export const TOPOLOGY_FILTERS: { id: KindFilter; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'site', label: 'Sites' },
  { id: 'worktree', label: 'Worktrees' },
  { id: 'proxy', label: 'Proxy' },
  { id: 'runtime', label: 'PHP & Services' },
  { id: 'data', label: 'DB, Redis & Tunnels' },
];

export function groupOfKind(kind: string): Exclude<KindFilter, 'all'> {
  if (kind === 'site') return 'site';
  if (kind === 'worktree') return 'worktree';
  if (kind === 'proxy') return 'proxy';
  if (kind === 'php_pool' || kind === 'service') return 'runtime';
  return 'data';
}

export function kindLabel(kind: string): string {
  if (kind === 'worktree') return 'Worktree';
  if (kind === 'php_pool') return 'PHP pool';
  if (kind === 'db') return 'Database';
  if (kind === 'redis') return 'Redis';
  if (kind === 'tunnel') return 'SSH tunnel';
  return kind.charAt(0).toUpperCase() + kind.slice(1);
}

export function buildConflictMap(conflicts: TopologyConflict[]): Map<string, 'warn' | 'error'> {
  const map = new Map<string, 'warn' | 'error'>();
  for (const c of conflicts) {
    const sev: 'warn' | 'error' = c.severity === 'error' ? 'error' : 'warn';
    for (const id of c.nodes ?? []) {
      if (map.get(id) !== 'error') map.set(id, sev);
    }
  }
  return map;
}

export function nodeStatusTone(
  status: string,
  nodeId: string,
  conflictMap: Map<string, 'warn' | 'error'>,
): 'ok' | 'warn' | 'err' | 'off' {
  const cSev = conflictMap.get(nodeId);
  if (cSev === 'error' || status === 'conflict' || status === 'error') return 'err';
  if (status === 'running' || status === 'tls' || status === 'active') return 'ok';
  if (cSev === 'warn' || status === 'missing') return 'warn';
  return 'off';
}

export function buildColumns(nodes: TopologyNode[]) {
  return [
    {
      id: 'site',
      title: 'Sites & Worktrees',
      nodes: nodes.filter((n) => n.kind === 'site' || n.kind === 'worktree'),
    },
    { id: 'proxy', title: 'Proxy', nodes: nodes.filter((n) => n.kind === 'proxy') },
    {
      id: 'runtime',
      title: 'PHP Pools & Services',
      nodes: nodes.filter((n) => n.kind === 'php_pool' || n.kind === 'service'),
    },
    {
      id: 'data',
      title: 'DB / Redis / Tunnels',
      nodes: nodes.filter((n) => n.kind === 'db' || n.kind === 'redis' || n.kind === 'tunnel'),
    },
  ];
}

export function computeEdgeGeoms(
  graphEl: HTMLDivElement,
  nodeEls: Map<string, HTMLButtonElement>,
  edges: TopologyEdge[],
  visibleIds: Set<string>,
  conflictMap: Map<string, 'warn' | 'error'>,
  selectedId: string,
): { w: number; h: number; geoms: EdgeGeom[] } {
  const base = graphEl.getBoundingClientRect();
  const w = Math.max(graphEl.scrollWidth, base.width);
  const h = Math.max(graphEl.scrollHeight, base.height);
  const geoms: EdgeGeom[] = [];

  for (const e of edges) {
    if (!visibleIds.has(e.from) || !visibleIds.has(e.to)) continue;
    const a = nodeEls.get(e.from);
    const b = nodeEls.get(e.to);
    if (!a || !b) continue;
    const ra = a.getBoundingClientRect();
    const rb = b.getBoundingClientRect();
    const axCenter = ra.left - base.left + graphEl.scrollLeft + ra.width / 2;
    const bxCenter = rb.left - base.left + graphEl.scrollLeft + rb.width / 2;
    const leftToRight = bxCenter >= axCenter;
    const x1 = leftToRight ? ra.right - base.left + graphEl.scrollLeft : ra.left - base.left + graphEl.scrollLeft;
    const y1 = ra.top - base.top + graphEl.scrollTop + ra.height / 2;
    const x2 = leftToRight ? rb.left - base.left + graphEl.scrollLeft : rb.right - base.left + graphEl.scrollLeft;
    const y2 = rb.top - base.top + graphEl.scrollTop + rb.height / 2;
    const dx = Math.max(36, Math.abs(x2 - x1) * 0.45);
    const c1x = leftToRight ? x1 + dx : x1 - dx;
    const c2x = leftToRight ? x2 - dx : x2 + dx;
    const focus = Boolean(selectedId && (e.from === selectedId || e.to === selectedId));
    const dim = Boolean(selectedId && !focus);
    let stroke = 'var(--accent)';
    if (conflictMap.has(e.from) && conflictMap.has(e.to)) stroke = 'var(--red)';
    else if (!e.active) stroke = 'var(--border-strong)';
    else if (e.kind === 'fastcgi' || e.kind === 'tunnel') stroke = 'var(--teal)';

    geoms.push({
      id: e.id,
      d: `M ${x1} ${y1} C ${c1x} ${y1}, ${c2x} ${y2}, ${x2} ${y2}`,
      stroke,
      dashed: !e.active,
      dim,
      focus,
    });
  }
  return { w, h, geoms };
}

export function formatShortTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}
