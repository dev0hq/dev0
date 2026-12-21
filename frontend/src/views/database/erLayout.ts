import type { ERDiagram, ERTable, ForeignKeyEdge } from '../../lib/types';

export const HEADER_H = 32;
export const ROW_H = 22;
const PAD_BOTTOM = 6;
const GAP_X = 76;
const GAP_Y = 44;
const MARGIN = 40;
export const MIN_SCALE = 0.2;
export const MAX_SCALE = 3;

export interface NodeLayout {
  table: ERTable;
  x: number;
  y: number;
  w: number;
  h: number;
  colY: Map<string, number>;
  fkCols: Set<string>;
}

export interface EdgeLayout {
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

export interface ERGraphLayout {
  nodes: NodeLayout[];
  edges: EdgeLayout[];
  width: number;
  height: number;
}

export function computeERLayout(diagram: ERDiagram | null): ERGraphLayout {
  const tables = diagram?.tables ?? [];
  const edges = diagram?.edges ?? [];
  if (tables.length === 0) {
    return { nodes: [], edges: [], width: 0, height: 0 };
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
}

export function clampScale(next: number): number {
  return Math.max(MIN_SCALE, Math.min(MAX_SCALE, next));
}

export function crowFootPath(x: number, y: number, dir: -1 | 1): string {
  const tipX = x;
  const backX = x + dir * 9;
  return `M ${backX} ${y - 4.5} L ${tipX} ${y} L ${backX} ${y + 4.5}`;
}

export function oneTickPath(x: number, y: number, dir: -1 | 1): string {
  const tx = x + dir * 7;
  return `M ${tx} ${y - 4.5} L ${tx} ${y + 4.5}`;
}
