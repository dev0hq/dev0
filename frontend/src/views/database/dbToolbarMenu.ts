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
  onNewDatabase: () => void;
  onNewTable: () => void;
  onOpenDdl: () => void;
  onOpenDesigner: () => void;
  onTogglePluginDb: () => void;
  onExportSQL: () => void;
  onImportSQL: () => void;
  onSnapshot: () => void;
  onRefresh: () => void;
}): UiMenuItem[] {
  const canCreateDb = Boolean(opts.active && !opts.active.readOnly && opts.active.engine !== 'sqlite');
  const items: UiMenuItem[] = [
    { id: 'new-conn', label: 'New connection', icon: 'plus', onSelect: opts.onNewConn },
    {
      id: 'new-db',
      label: 'New database…',
      icon: 'database',
      disabled: !canCreateDb,
      onSelect: opts.onNewDatabase,
    },
    {
      id: 'new-table',
      label: 'New table…',
      icon: 'table',
      disabled: !opts.active || opts.active.readOnly,
      onSelect: opts.onNewTable,
    },
    {
      id: 'table-ddl',
      label: opts.activeTable ? 'Inspect table DDL…' : 'DDL SQL designer…',
      icon: 'code',
      disabled: !opts.active,
      onSelect: opts.activeTable ? opts.onOpenDdl : opts.onOpenDesigner,
    },
  ];
  if (opts.pluginCount > 0) {
    items.push({
      id: 'plugin-db',
      label: opts.pluginDbOpen ? 'Hide Plugins drawer' : `Plugins (${opts.pluginCount})`,
      icon: 'plug',
      onSelect: opts.onTogglePluginDb,
    });
  }
  items.push(
    { kind: 'separator', id: 'sep-io' },
    {
      id: 'export-sql',
      label: 'Export SQL…',
      icon: 'save',
      disabled: !opts.active,
      onSelect: opts.onExportSQL,
    },
    {
      id: 'import-sql',
      label: opts.importingSQL ? 'Importing…' : 'Import SQL…',
      icon: 'upload',
      disabled: !opts.active || opts.active.readOnly || opts.importingSQL,
      onSelect: opts.onImportSQL,
    },
    {
      id: 'snapshot',
      label: opts.dumping ? 'Saving…' : 'Snapshot',
      icon: 'download',
      disabled: !opts.active || opts.dumping,
      onSelect: opts.onSnapshot,
    },
    { kind: 'separator', id: 'sep-refresh' },
    { id: 'refresh', label: 'Refresh', icon: 'refresh', onSelect: opts.onRefresh },
  );
  return items;
}
