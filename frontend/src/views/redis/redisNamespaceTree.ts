import type { RedisKeyInfo } from '../../lib/types';

export interface NamespaceFolderNode {
  kind: 'folder';
  id: string;
  label: string;
  fullPrefix: string;
  depth: number;
  keyCount: number;
  keys: string[];
  children: NamespaceTreeNode[];
}

export interface NamespaceKeyNode {
  kind: 'key';
  id: string;
  label: string;
  depth: number;
  item: RedisKeyInfo;
}

export type NamespaceTreeNode = NamespaceFolderNode | NamespaceKeyNode;

interface MutableFolder {
  label: string;
  fullPrefix: string;
  folders: Map<string, MutableFolder>;
  leaves: RedisKeyInfo[];
}

function finalizeFolder(folder: MutableFolder, depth: number): NamespaceFolderNode {
  const folderChildren: NamespaceFolderNode[] = [];
  const sortedFolderNames = [...folder.folders.keys()].sort((a, b) => a.localeCompare(b));
  for (const name of sortedFolderNames) {
    const child = folder.folders.get(name)!;
    folderChildren.push(finalizeFolder(child, depth + 1));
  }
  const sortedLeaves = [...folder.leaves].sort((a, b) => a.key.localeCompare(b.key));
  const leafChildren: NamespaceKeyNode[] = sortedLeaves.map((item) => {
    const segs = item.key.split(':');
    return {
      kind: 'key',
      id: `k:${item.key}`,
      label: segs[segs.length - 1] || item.key,
      depth: depth + 1,
      item,
    };
  });

  const keys: string[] = [];
  for (const fc of folderChildren) keys.push(...fc.keys);
  for (const lf of sortedLeaves) keys.push(lf.key);

  return {
    kind: 'folder',
    id: `f:${folder.fullPrefix}`,
    label: folder.label,
    fullPrefix: folder.fullPrefix,
    depth,
    keyCount: keys.length,
    keys,
    children: [...folderChildren, ...leafChildren],
  };
}

/** Groups scanned Redis keys into a sorted collapsible namespace tree split by delimiter (default ":"). */
export function buildNamespaceTree(items: RedisKeyInfo[], delimiter = ':'): NamespaceTreeNode[] {
  const root: MutableFolder = { label: '', fullPrefix: '', folders: new Map(), leaves: [] };
  for (const item of items) {
    const parts = delimiter ? item.key.split(delimiter) : [item.key];
    if (parts.length <= 1) {
      root.leaves.push(item);
      continue;
    }
    let cur = root;
    let prefix = '';
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i] || '(empty)';
      prefix = prefix ? `${prefix}${delimiter}${seg}` : seg;
      let next = cur.folders.get(seg);
      if (!next) {
        next = { label: seg, fullPrefix: prefix, folders: new Map(), leaves: [] };
        cur.folders.set(seg, next);
      }
      cur = next;
    }
    cur.leaves.push(item);
  }

  const out: NamespaceTreeNode[] = [];
  const sortedRoots = [...root.folders.keys()].sort((a, b) => a.localeCompare(b));
  for (const name of sortedRoots) {
    out.push(finalizeFolder(root.folders.get(name)!, 0));
  }
  const sortedRootLeaves = [...root.leaves].sort((a, b) => a.key.localeCompare(b.key));
  for (const item of sortedRootLeaves) {
    out.push({ kind: 'key', id: `k:${item.key}`, label: item.key, depth: 0, item });
  }
  return out;
}

/** Flattens visible tree nodes according to the current expanded folder IDs. */
export function flattenVisibleTree(nodes: NamespaceTreeNode[], expanded: ReadonlySet<string>): NamespaceTreeNode[] {
  const out: NamespaceTreeNode[] = [];
  const visit = (list: NamespaceTreeNode[]) => {
    for (const node of list) {
      out.push(node);
      if (node.kind === 'folder' && expanded.has(node.id)) {
        visit(node.children);
      }
    }
  };
  visit(nodes);
  return out;
}
