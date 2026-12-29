<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, type UiMenuItem } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';
  import type { DatabaseInfo } from '../../modules/database/api';

  interface Props {
    conn: DBConnection;
    selectedId: string;
    activeDatabase: string;
    databases: DatabaseInfo[];
    loading: boolean;
    pinnedDatabases: Record<string, boolean>;
    showSystemDbs: boolean;
    onPickConn: (id: string) => void;
    onSelectDatabase?: (connId: string, dbName: string) => void;
    onTogglePinDatabase?: (connId: string, dbName: string) => void;
    onNewDatabase?: (conn: DBConnection) => void;
    onDropDatabase?: (conn: DBConnection, dbName: string) => void;
  }

  let {
    conn,
    selectedId,
    activeDatabase,
    databases,
    loading,
    pinnedDatabases,
    showSystemDbs,
    onPickConn,
    onSelectDatabase,
    onTogglePinDatabase,
    onNewDatabase,
    onDropDatabase,
  }: Props = $props();

  const fmtSize = (b: number) =>
    b >= 1e9
      ? `${(b / 1073741824).toFixed(2)} GB`
      : b >= 1048576
        ? `${(b / 1048576).toFixed(1)} MB`
        : b >= 1024
          ? `${(b / 1024).toFixed(1)} KB`
          : `${b} B`;

  const visibleDbs = $derived.by(() => {
    const fallback: DatabaseInfo[] =
      conn.engine === 'sqlite' && conn.filePath
        ? [
            {
              name: conn.filePath.split(/[\\/]/).pop() || conn.filePath,
              sizeBytes: 0,
              tableCount: 0,
              path: conn.filePath,
            },
          ]
        : [];
    return (databases.length > 0 ? databases : fallback)
      .filter((d) => showSystemDbs || !d.isSystem)
      .sort(
        (a, b) =>
          Number(Boolean(pinnedDatabases[`${conn.id}:${b.name}`])) -
            Number(Boolean(pinnedDatabases[`${conn.id}:${a.name}`])) || a.name.localeCompare(b.name),
      );
  });

  function dbMenu(db: DatabaseInfo): UiMenuItem[] {
    const items: UiMenuItem[] = [];
    if (onTogglePinDatabase) {
      items.push({
        id: 'pin',
        label: pinnedDatabases[`${conn.id}:${db.name}`] ? 'Unpin database' : 'Pin database',
        icon: 'bookmark',
        onSelect: () => onTogglePinDatabase(conn.id, db.name),
      });
    }
    if (onDropDatabase && conn.engine !== 'sqlite' && !db.isSystem && !conn.readOnly) {
      items.push(
        { kind: 'separator', id: 's' },
        {
          id: 'drop',
          label: 'Drop database…',
          icon: 'trash',
          danger: true,
          onSelect: () => onDropDatabase(conn, db.name),
        },
      );
    }
    return items;
  }
</script>

<div class="db-kids" role="group">
  {#if loading}
    <div class="kid-note muted">Loading databases…</div>
  {:else if visibleDbs.length === 0}
    <div class="kid-note muted">No databases found</div>
  {:else}
    {#each visibleDbs as db (db.name)}
      {const act = $derived(conn.id === selectedId && activeDatabase === db.name)}
      {const pin = $derived(Boolean(pinnedDatabases[`${conn.id}:${db.name}`]))}
      {const items = $derived(dbMenu(db))}
      <div class={['list-row db-row', { 'sel-row': Boolean(act), 'is-sys': Boolean(db.isSystem) }]}>
        <button
          class="list-row-main db-btn"
          type="button"
          aria-pressed={act}
          onclick={() => (onSelectDatabase ? onSelectDatabase(conn.id, db.name) : onPickConn(conn.id))}
        >
          <Icon name="database" size={12} />
          <span class="mono truncate flex-1 db-nm" title={db.path || db.name}>{db.name}</span>
          {#if db.tableCount > 0}<span class="mono tag muted">{db.tableCount}t</span>{/if}
          {#if db.sizeBytes > 0}<span class="mono tag muted">{fmtSize(db.sizeBytes)}</span>{/if}
        </button>
        <div class={['row-hover-actions', { 'pin-on': Boolean(pin) }]}>
          {#if onTogglePinDatabase}
            <button
              class={['btn-icon sm', { pinned: Boolean(pin) }]}
              type="button"
              aria-pressed={pin}
              title={`${pin ? 'Unpin' : 'Pin'} ${db.name}`}
              aria-label={`${pin ? 'Unpin' : 'Pin'} ${db.name}`}
              onclick={() => onTogglePinDatabase(conn.id, db.name)}
            >
              <Icon name="bookmark" size={11} />
            </button>
          {/if}
          {#if items.length > 0}
            <UiDropdownMenu
              triggerClass="btn-icon sm"
              triggerIcon="more-horizontal"
              triggerIconSize={12}
              align="end"
              ariaLabel={`Actions for ${db.name}`}
              {items}
            />
          {/if}
        </div>
      </div>
    {/each}
  {/if}
  {#if onNewDatabase && conn.engine !== 'sqlite' && !conn.readOnly}
    <button class="db-new" type="button" onclick={() => onNewDatabase(conn)}>
      <Icon name="plus" size={11} />
      <span>New database</span>
    </button>
  {/if}
</div>

<style>
  .db-kids {
    display: flex;
    flex-direction: column;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
  }
  .db-row {
    padding: 4px 8px 4px 26px;
    gap: 4px;
    border-bottom-color: color-mix(in srgb, var(--border) 60%, transparent);
  }
  .db-row.is-sys {
    opacity: 0.72;
  }
  .db-btn {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
    color: var(--text-2);
  }
  .db-row.sel-row .db-btn {
    color: var(--text);
    font-weight: 600;
  }
  .db-nm {
    font-size: 0.8214rem;
  }
  .tag {
    font-size: 0.7143rem;
    flex: none;
  }
  .pin-on {
    opacity: 1;
    pointer-events: auto;
  }
  .pinned {
    color: var(--accent);
  }
  .kid-note,
  .db-new {
    padding: 5px 12px 5px 28px;
    font-size: 0.7857rem;
  }
  .db-new {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--muted);
    text-align: left;
  }
  .db-new:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
</style>
