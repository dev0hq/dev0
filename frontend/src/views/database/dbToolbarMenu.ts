import type { UiMenuItem } from '../../components/ui';
import type { DBConnection } from '../../lib/types';

export function buildDbToolbarMenuItems(opts: {
  active: DBConnection | null;
  activeTable: string;
  importingSQL: boolean;
  dumping: boolean;
  pluginCount: number;
  pluginDbOpen: boolean;
  onNewConn: () => void;
  onOpenDdl: () => void;
  onOpenDesigner: () => void;
  onTogglePluginDb: () => void;
  onImportSQL: () => void;
  onSnapshot: () => void;
  onRefresh: () => void;
}): UiMenuItem[] {
  const items: UiMenuItem[] = [
    { id: 'new-conn', label: 'New connection', icon: 'plus', onSelect: opts.onNewConn },
    {
      id: 'table-ddl',
      label: opts.activeTable ? 'Inspect table DDL…' : 'New table / DDL…',
      icon: 'code',
      disabled: !opts.active,
      onSelect: opts.onOpenDdl,
    },
    {
      id: 'new-table',
      label: 'Visual DDL Designer…',
      icon: 'layers',
      disabled: !opts.active,
      onSelect: opts.onOpenDesigner,
    },
  ];
  if (opts.pluginCount > 0) {
    items.push({
      id: 'plugin-db',
      label: opts.pluginDbOpen ? 'Hide Plugin DB drawer' : `Plugin DB (${opts.pluginCount})`,
      icon: 'plug',
      onSelect: opts.onTogglePluginDb,
    });
  }
  items.push(
    { kind: 'separator', id: 'sep-io' },
    {
      id: 'import-sql',
      label: opts.importingSQL ? 'Importing…' : 'Import .sql',
      icon: 'upload',
      disabled: !opts.active || opts.active.readOnly || opts.importingSQL,
      onSelect: opts.onImportSQL,
    },
    {
      id: 'snapshot',
      label: opts.dumping ? 'Saving…' : opts.active?.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql',
      icon: 'download',
      disabled: !opts.active || opts.dumping,
      onSelect: opts.onSnapshot,
    },
    { kind: 'separator', id: 'sep-refresh' },
    { id: 'refresh', label: 'Refresh connections', icon: 'refresh', onSelect: opts.onRefresh },
  );
  return items;
}
