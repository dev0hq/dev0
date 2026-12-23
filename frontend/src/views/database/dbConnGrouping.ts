import type { DBConnection } from '../../lib/types.ts';

export type ConnGroupMode = 'folder' | 'env' | 'flat';

export type ConnEnvKey = 'production' | 'staging' | 'local';

export const UNGROUPED_FOLDER_KEY = 'folder:__ungrouped__';

export const ENV_GROUP_ORDER: readonly ConnEnvKey[] = ['production', 'staging', 'local'];

const ENV_GROUP_LABELS: Record<ConnEnvKey, string> = {
  production: 'Production',
  staging: 'Staging',
  local: 'Local',
};

export interface ConnGroupNode {
  key: string;
  label: string;
  depth: number;
  env?: ConnEnvKey;
  conns: DBConnection[];
  children: ConnGroupNode[];
  totalCount: number;
}

/** Normalizes a `/`- or `\`-separated folder path, trimming segments and collapsing empty parts. */
export function normalizeFolderPath(raw?: string): string {
  if (!raw) return '';
  return raw
    .replace(/\\/g, '/')
    .split('/')
    .map((seg) => seg.trim())
    .filter((seg) => seg.length > 0)
    .join('/');
}

/** Returns sorted unique normalized non-empty folder paths for autocomplete. */
export function extractUniqueFolders(conns: DBConnection[]): string[] {
  const seen = new Map<string, string>();
  for (const c of conns) {
    const normalized = normalizeFolderPath(c.folder);
    if (!normalized) continue;
    const key = normalized.toLowerCase();
    if (!seen.has(key)) seen.set(key, normalized);
  }
  return Array.from(seen.values()).sort((a, b) => a.localeCompare(b));
}

/** Filters connections by label, folder, engine, host, database name, or SSH bastion label. */
export function filterConnections(
  conns: DBConnection[],
  query: string,
  sshLabelById?: Map<string, string>,
): DBConnection[] {
  const q = query.trim().toLowerCase();
  if (!q) return conns;
  return conns.filter((c) => {
    const sshLabel = c.sshHostId ? (sshLabelById?.get(c.sshHostId) ?? '') : '';
    const haystack = [c.label, normalizeFolderPath(c.folder), c.engine, c.host, c.databaseName, sshLabel]
      .join(' ')
      .toLowerCase();
    return haystack.includes(q);
  });
}

function normalizeEnvKey(env?: string): ConnEnvKey {
  if (env === 'production' || env === 'staging') return env;
  return 'local';
}

function sortConnsByLabel(conns: DBConnection[]): DBConnection[] {
  return [...conns].sort((a, b) => a.label.localeCompare(b.label));
}

interface MutableFolderNode {
  key: string;
  label: string;
  depth: number;
  conns: DBConnection[];
  childMap: Map<string, MutableFolderNode>;
}

function finalizeFolderNode(node: MutableFolderNode): ConnGroupNode {
  const children = Array.from(node.childMap.values())
    .sort((a, b) => a.label.localeCompare(b.label))
    .map(finalizeFolderNode);
  const conns = sortConnsByLabel(node.conns);
  const totalCount = conns.length + children.reduce((sum, child) => sum + child.totalCount, 0);
  return { key: node.key, label: node.label, depth: node.depth, conns, children, totalCount };
}

/** Builds a nested connection tree grouped by folder path, environment, or flat list. */
export function buildConnGroupTree(conns: DBConnection[], mode: ConnGroupMode): ConnGroupNode[] {
  if (conns.length === 0) return [];

  if (mode === 'flat') {
    return [{ key: 'flat:all', label: '', depth: 0, conns: [...conns], children: [], totalCount: conns.length }];
  }

  if (mode === 'env') {
    const buckets: Record<ConnEnvKey, DBConnection[]> = { production: [], staging: [], local: [] };
    for (const c of conns) {
      buckets[normalizeEnvKey(c.env)].push(c);
    }
    const nodes: ConnGroupNode[] = [];
    for (const env of ENV_GROUP_ORDER) {
      if (buckets[env].length === 0) continue;
      const sorted = sortConnsByLabel(buckets[env]);
      nodes.push({
        key: `env:${env}`,
        label: ENV_GROUP_LABELS[env],
        depth: 0,
        env,
        conns: sorted,
        children: [],
        totalCount: sorted.length,
      });
    }
    return nodes;
  }

  const rootMap = new Map<string, MutableFolderNode>();
  const ungrouped: DBConnection[] = [];

  for (const c of conns) {
    const normalized = normalizeFolderPath(c.folder);
    if (!normalized) {
      ungrouped.push(c);
      continue;
    }
    const parts = normalized.split('/');
    let currentMap = rootMap;
    let currentNode: MutableFolderNode | undefined;
    let keyPath = '';

    for (let depth = 0; depth < parts.length; depth++) {
      const seg = parts[depth];
      const segKey = seg.toLowerCase();
      keyPath = keyPath ? `${keyPath}/${segKey}` : segKey;
      let next = currentMap.get(segKey);
      if (!next) {
        next = { key: `folder:${keyPath}`, label: seg, depth, conns: [], childMap: new Map() };
        currentMap.set(segKey, next);
      }
      currentNode = next;
      currentMap = next.childMap;
    }
    currentNode?.conns.push(c);
  }

  const nodes = Array.from(rootMap.values())
    .sort((a, b) => a.label.localeCompare(b.label))
    .map(finalizeFolderNode);

  if (ungrouped.length > 0) {
    const sorted = sortConnsByLabel(ungrouped);
    nodes.push({
      key: UNGROUPED_FOLDER_KEY,
      label: nodes.length > 0 ? 'Ungrouped' : '',
      depth: 0,
      conns: sorted,
      children: [],
      totalCount: sorted.length,
    });
  }

  return nodes;
}
