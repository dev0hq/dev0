import type {
  CommandEntry,
  ModalSpec,
  ModuleGroup,
  ModuleManifest,
  ModuleSpec,
  QuickActionSpec,
  ShellContext,
  StatusItemSpec,
} from './moduleTypes.ts';

export const RAIL_GROUPS: ReadonlyArray<{ id: ModuleGroup; label: string }> = [
  { id: 'stack', label: 'Local Stack' },
  { id: 'data', label: 'Data & API' },
  { id: 'remote', label: 'Remote & Shell' },
  { id: 'inspect', label: 'Inspect & Code' },
];

export interface RailCluster {
  id: ModuleGroup | 'other';
  label: string;
  modules: ModuleSpec[];
}

function compareModules(a: ModuleSpec, b: ModuleSpec): number {
  if (a.order !== b.order) return a.order - b.order;
  return a.id.localeCompare(b.id);
}

function compareClusterModules(a: ModuleSpec, b: ModuleSpec): number {
  const aOrd = a.groupOrder ?? a.order;
  const bOrd = b.groupOrder ?? b.order;
  if (aOrd !== bOrd) return aOrd - bOrd;
  return compareModules(a, b);
}

/** Sort specs deterministically and reject duplicate IDs. */
export function sortAndValidateModules(specs: ModuleSpec[]): ModuleSpec[] {
  const seen = new Set<string>();
  const copy = [...specs];
  for (const mod of copy) {
    if (!mod.id) throw new Error('Module id cannot be empty');
    if (seen.has(mod.id)) throw new Error(`Duplicate module id: ${mod.id}`);
    seen.add(mod.id);
  }
  copy.sort(compareModules);
  return copy;
}

/** Overlay authoritative backend manifest metadata onto discovered frontend specs. */
export function mergeModulesWithManifests(specs: ModuleSpec[], manifests?: ModuleManifest[]): ModuleSpec[] {
  if (!manifests || manifests.length === 0) {
    return sortAndValidateModules(specs);
  }
  const byId = new Map(manifests.map((m) => [m.id, m]));
  const merged = specs.map((spec) => {
    const man = byId.get(spec.id);
    if (!man) return spec;
    return {
      ...spec,
      label: man.label || spec.label,
      description: man.description || spec.description,
      icon: man.icon || spec.icon,
      order: man.order,
      defaultEnabled: man.defaultEnabled,
      pinnedBottom: man.pinnedBottom ?? spec.pinnedBottom,
      keepAlive: man.keepAlive ?? spec.keepAlive,
      required: man.required ?? spec.required,
    };
  });
  return sortAndValidateModules(merged);
}

/** Return enabled modules (preferring opt-out disabledIds so new modules appear automatically). */
export function getVisibleModules(specs: ModuleSpec[], enabledIds?: string[], disabledIds?: string[]): ModuleSpec[] {
  let enabled: Set<string>;
  if (Array.isArray(disabledIds)) {
    const disabled = new Set(disabledIds);
    enabled = new Set(
      specs.filter((m) => (m.defaultEnabled !== false && !disabled.has(m.id)) || m.required).map((m) => m.id),
    );
  } else {
    enabled =
      enabledIds && enabledIds.length > 0
        ? new Set(enabledIds)
        : new Set(specs.filter((m) => m.defaultEnabled !== false || m.required).map((m) => m.id));
  }
  for (const m of specs) {
    if (m.required) enabled.add(m.id);
  }
  return specs.filter((m) => enabled.has(m.id));
}

/** Group top rail modules into canonical domain clusters, omitting empty clusters. */
export function groupRailModules(top: ModuleSpec[]): RailCluster[] {
  const buckets = new Map<ModuleGroup | 'other', ModuleSpec[]>();
  for (const mod of top) {
    const key: ModuleGroup | 'other' = mod.group ?? 'other';
    let list = buckets.get(key);
    if (!list) {
      list = [];
      buckets.set(key, list);
    }
    list.push(mod);
  }
  const clusters: RailCluster[] = [];
  for (const group of RAIL_GROUPS) {
    const list = buckets.get(group.id);
    if (list && list.length > 0) {
      clusters.push({ id: group.id, label: group.label, modules: [...list].sort(compareClusterModules) });
    }
  }
  const other = buckets.get('other');
  if (other && other.length > 0) {
    clusters.push({ id: 'other', label: '', modules: [...other].sort(compareClusterModules) });
  }
  return clusters;
}

export function partitionRailModules(visible: ModuleSpec[]): {
  top: ModuleSpec[];
  groups: RailCluster[];
  bottom: ModuleSpec[];
} {
  const rawTop = visible.filter((m) => !m.pinnedBottom);
  const groups = groupRailModules(rawTop);
  return {
    top: groups.flatMap((g) => g.modules),
    groups,
    bottom: visible.filter((m) => Boolean(m.pinnedBottom)),
  };
}

export function getKeepAliveIds(specs: ModuleSpec[]): Set<string> {
  return new Set(specs.filter((m) => m.keepAlive).map((m) => m.id));
}

export function collectCommands(visible: ModuleSpec[], ctx: ShellContext): CommandEntry[] {
  const out: CommandEntry[] = visible.map((m) => ({
    id: `nav-${m.id}`,
    label: `Open ${m.label}`,
    group: 'Module',
    action: () => ctx.selectView(m.id),
  }));
  for (const m of visible) {
    if (m.commands) {
      out.push(...m.commands(ctx));
    }
  }
  return out;
}

export function collectStatusItems(visible: ModuleSpec[], ctx: ShellContext): StatusItemSpec[] {
  const items: StatusItemSpec[] = [];
  for (const m of visible) {
    if (!m.statusItems) continue;
    for (const item of m.statusItems) {
      if (!item.visible || item.visible(ctx)) {
        items.push(item);
      }
    }
  }
  items.sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
  return items;
}

export function collectQuickActions(visible: ModuleSpec[], ctx: ShellContext): QuickActionSpec[] {
  const actions: QuickActionSpec[] = [];
  for (const m of visible) {
    if (m.quickActions) actions.push(...m.quickActions);
  }
  // Suppress unused warning while allowing future context-aware filtering.
  void ctx;
  actions.sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
  return actions;
}

export function collectModals(visible: ModuleSpec[]): ModalSpec[] {
  const out: ModalSpec[] = [];
  for (const m of visible) {
    if (m.modals) out.push(...m.modals);
  }
  return out;
}
