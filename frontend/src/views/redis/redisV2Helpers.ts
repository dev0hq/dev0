import type { RedisPrefixMemNode } from '../../modules/redis/api';

export interface FlatPrefixRow {
  path: string;
  label: string;
  depth: number;
  keyCount: number;
  memoryBytes: number;
  hasChildren: boolean;
}

export function splitLuaList(raw: string): string[] {
  return raw
    .split(/[\r\n,]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function formatLuaOutput(val: unknown): string {
  if (val === null || val === undefined) return '(nil)';
  if (typeof val === 'string') return val;
  try {
    return JSON.stringify(val, null, 2);
  } catch {
    return String(val);
  }
}

export function parsePipelineCommands(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('#'));
}

export function flattenPrefixTree(tree: RedisPrefixMemNode[], expanded: Set<string>): FlatPrefixRow[] {
  const out: FlatPrefixRow[] = [];
  const walk = (nodes: RedisPrefixMemNode[], depth: number, parentPath: string) => {
    for (const n of nodes) {
      const path = parentPath ? `${parentPath}/${n.prefix}` : n.prefix;
      const hasChildren = Boolean(n.children && n.children.length > 0);
      out.push({ path, label: n.prefix, depth, keyCount: n.keyCount, memoryBytes: n.memoryBytes, hasChildren });
      if (hasChildren && expanded.has(path)) walk(n.children!, depth + 1, path);
    }
  };
  walk(tree, 0, '');
  return out;
}
