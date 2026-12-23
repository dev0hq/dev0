<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { DBConnection, SSHHost } from '../../lib/types';
  import type { DatabaseInfo, DiscoveredDBSource } from '../../modules/database/api';
  import type { PluginInfo } from '../../modules/plugins/api';
  import DbConnectionDbTree from './DbConnectionDbTree.svelte';
  import DbConnectionDialog from './DbConnectionDialog.svelte';

  interface Props {
    sqlConns: DBConnection[];
    sshHosts: SSHHost[];
    engines: string[];
    pluginDrivers?: PluginInfo[];
    unifiedSources?: DiscoveredDBSource[];
    selectedId: string;
    activeDatabase?: string;
    serverDatabasesByConn?: Record<string, DatabaseInfo[]>;
    expandedConns?: Record<string, boolean>;
    loadingDbsByConn?: Record<string, boolean>;
    pinnedDatabases?: Record<string, boolean>;
    showSystemDbs?: boolean;
    loading: boolean;
    form: DBConnection;
    password: string;
    formErr: string;
    editingId: string;
    testingId: string;
    formOpen: boolean;
    onPickConn: (id: string) => void;
    onPopOutConn?: (c: DBConnection) => void;
    onEditConn: (c: DBConnection) => void;
    onCancelEdit: () => void;
    onTestConn: (c: DBConnection) => void;
    onDeleteConn: (c: DBConnection) => void;
    onToggleForm: () => void;
    onPickSQLiteFile: () => void;
    onPasswordChange: (val: string) => void;
    onSave: () => void;
    onOpenPluginDb?: (plugin: PluginInfo) => void;
    onAdoptUnifiedSource?: (src: DiscoveredDBSource) => void;
    onToggleExpandConn?: (connId: string) => void;
    onSelectDatabase?: (connId: string, dbName: string) => void;
    onTogglePinDatabase?: (connId: string, dbName: string) => void;
    onToggleShowSystemDbs?: () => void;
    onNewDatabase?: (conn: DBConnection) => void;
    onDropDatabase?: (conn: DBConnection, dbName: string) => void;
  }

  let {
    sqlConns,
    sshHosts,
    engines,
    pluginDrivers = [],
    unifiedSources = [],
    selectedId,
    activeDatabase = '',
    serverDatabasesByConn = {},
    expandedConns = {},
    loadingDbsByConn = {},
    pinnedDatabases = {},
    showSystemDbs = false,
    loading,
    form = $bindable(),
    password,
    formErr,
    editingId,
    testingId,
    formOpen,
    onPickConn,
    onPopOutConn,
    onEditConn,
    onCancelEdit,
    onTestConn,
    onDeleteConn,
    onToggleForm,
    onPickSQLiteFile,
    onPasswordChange,
    onSave,
    onOpenPluginDb,
    onAdoptUnifiedSource,
    onToggleExpandConn,
    onSelectDatabase,
    onTogglePinDatabase,
    onToggleShowSystemDbs,
    onNewDatabase,
    onDropDatabase,
  }: Props = $props();

  let connFilter = $state('');
  const q = $derived(connFilter.trim().toLowerCase());
  const filteredConns = $derived(
    q
      ? sqlConns.filter((c) => `${c.label} ${c.engine} ${c.host} ${c.databaseName}`.toLowerCase().includes(q))
      : sqlConns,
  );
  const totalCount = $derived(sqlConns.length + pluginDrivers.length + unifiedSources.length);
  const envTone = (e: string): 'ok' | 'warn' | 'err' => (e === 'production' ? 'err' : e === 'staging' ? 'warn' : 'ok');

  const extraRows = $derived([
    ...pluginDrivers.map((pl) => ({
      key: `pl:${pl.manifest.id}`,
      title: pl.manifest.name || pl.manifest.id,
      tag: 'plugin',
      sub: `db:driver · ${pl.manifest.id}`,
      tone: (pl.running ? 'ok' : 'warn') as 'ok' | 'warn' | 'err',
      hint: 'db:driver plugin',
      click: () => onOpenPluginDb?.(pl),
    })),
    ...unifiedSources.map((s) => ({
      key: `src:${s.id}`,
      title: s.label,
      tag: s.kind,
      sub: `${s.engine} · ${s.host}:${s.port}`,
      tone: envTone(s.env),
      hint: `Configure ${s.kind} DB "${s.label}"`,
      click: () => onAdoptUnifiedSource?.(s),
    })),
  ]);

  function connMenu(c: DBConnection): UiMenuItem[] {
    const items: UiMenuItem[] = [
      {
        id: 'test',
        label: testingId === c.id ? 'Testing…' : 'Test connection',
        icon: 'plug',
        disabled: testingId === c.id,
        onSelect: () => onTestConn(c),
      },
      { id: 'edit', label: 'Edit', icon: 'edit', onSelect: () => onEditConn(c) },
    ];
    if (onNewDatabase && c.engine !== 'sqlite' && !c.readOnly) {
      items.push({ id: 'new-db', label: 'New database…', icon: 'plus', onSelect: () => onNewDatabase(c) });
    }
    if (onPopOutConn) {
      items.push({ id: 'popout', label: 'Open in window', icon: 'external', onSelect: () => onPopOutConn(c) });
    }
    return [
      ...items,
      { kind: 'separator', id: 's' },
      { id: 'del', label: 'Delete', icon: 'trash', danger: true, onSelect: () => onDeleteConn(c) },
    ];
  }

  function closeDialog() {
    if (editingId) onCancelEdit();
    if (formOpen) onToggleForm();
  }
</script>

<div class="db-conns-section">
  <div class="wb-sidebar-head">
    <span class="sb-meta">Connections</span>
    <span class="mono sb-meta">{totalCount}</span>
    <span class="flex-1"></span>
    {#if onToggleShowSystemDbs}
      <UiButton
        variant="icon"
        size="sm"
        icon={showSystemDbs ? 'eye' : 'eye-off'}
        active={showSystemDbs}
        ariaPressed={showSystemDbs}
        title={showSystemDbs ? 'Hide system databases' : 'Show system databases'}
        ariaLabel={showSystemDbs ? 'Hide system databases' : 'Show system databases'}
        onclick={onToggleShowSystemDbs}
      />
    {/if}
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title="New connection"
      ariaLabel="New connection"
      onclick={() => {
        if (editingId) onCancelEdit();
        onToggleForm();
      }}
    />
  </div>

  <div class="sb-search">
    <Icon name="search" size={13} />
    <input
      class="sb-search-in flex-1"
      type="text"
      aria-label="Filter connections"
      placeholder="Filter connections…"
      bind:value={connFilter}
    />
    {#if connFilter}
      <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => (connFilter = '')}>
        <Icon name="close" size={11} />
      </button>
    {/if}
  </div>

  <div class="wb-sidebar-list" role="tree" aria-label="Database connections">
    {#if loading && totalCount === 0}
      <div class="stack-sm sb-pad">
        <div class="skel sb-skel"></div>
        <div class="skel sb-skel"></div>
      </div>
    {:else if totalCount === 0}
      <div class="row-between sb-pad muted">
        <span class="sb-note">No connections</span>
        <UiButton size="sm" icon="plus" onclick={onToggleForm}>Add</UiButton>
      </div>
    {:else}
      {#each filteredConns as c (c.id)}
        {@const open = Boolean(expandedConns[c.id])}
        <div role="treeitem" aria-expanded={open} aria-selected={c.id === selectedId}>
          <div class="list-row" class:sel-row={c.id === selectedId && !activeDatabase}>
            {#if onToggleExpandConn}
              <button
                class="btn-icon sm chev"
                type="button"
                aria-label={`${open ? 'Collapse' : 'Expand'} ${c.label}`}
                aria-expanded={open}
                onclick={() => onToggleExpandConn(c.id)}
              >
                <Icon name={open ? 'chevron-down' : 'chevron-right'} size={13} />
              </button>
            {/if}
            <button
              class="list-row-main"
              type="button"
              aria-pressed={c.id === selectedId}
              onclick={() => onPickConn(c.id)}
            >
              <span class="row-gap-sm min-w-0">
                <UiStatusDot tone={envTone(c.env)} title={`${c.env || 'local'}${c.readOnly ? ' · read-only' : ''}`} />
                <span class="list-row-title">{c.label}</span>
                {#if c.readOnly}<span class="tag mono muted">RO</span>{/if}
              </span>
              <span class="list-row-sub mono">
                {c.engine}{c.engine === 'sqlite' ? '' : ` · ${c.host}:${c.port}`}{c.sshHostId ? ' · SSH' : ''}
              </span>
            </button>
            <div class="row-hover-actions">
              <UiButton
                variant="icon"
                size="sm"
                icon="plug"
                disabled={testingId === c.id}
                loading={testingId === c.id}
                title={`Test ${c.label}`}
                ariaLabel={`Test connection ${c.label}`}
                onclick={() => onTestConn(c)}
              />
              <UiDropdownMenu
                triggerClass="btn-icon sm"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                align="end"
                ariaLabel={`Actions for ${c.label}`}
                items={connMenu(c)}
              />
            </div>
          </div>
          {#if open}
            <DbConnectionDbTree
              conn={c}
              {selectedId}
              {activeDatabase}
              databases={serverDatabasesByConn[c.id] ?? []}
              loading={Boolean(loadingDbsByConn[c.id])}
              {pinnedDatabases}
              {showSystemDbs}
              {onPickConn}
              {onSelectDatabase}
              {onTogglePinDatabase}
              {onNewDatabase}
              {onDropDatabase}
            />
          {/if}
        </div>
      {/each}

      {#if q && filteredConns.length === 0}
        <div class="sb-empty-match muted">No match for "{connFilter}".</div>
      {/if}

      {#each extraRows as r (r.key)}
        <div class="list-row">
          <button class="list-row-main" type="button" title={r.hint} onclick={r.click}>
            <span class="row-gap-sm min-w-0">
              <UiStatusDot tone={r.tone} title={r.hint} />
              <span class="list-row-title">{r.title}</span>
              <span class="tag mono muted">{r.tag}</span>
            </span>
            <span class="list-row-sub mono">{r.sub}</span>
          </button>
        </div>
      {/each}
    {/if}
  </div>
</div>

<DbConnectionDialog
  open={formOpen}
  {editingId}
  bind:form
  {password}
  {formErr}
  {engines}
  {sshHosts}
  onClose={closeDialog}
  {onPickSQLiteFile}
  {onPasswordChange}
  {onSave}
/>

<style>
  .db-conns-section {
    display: flex;
    flex-direction: column;
    flex: 1;
    height: 100%;
    min-height: 0;
  }
  .sb-meta {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .sb-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 8px 0 10px;
    height: 32px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--muted);
    flex: none;
  }
  .sb-search:focus-within {
    border-bottom-color: var(--accent);
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .sb-search-in {
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
  }
  .sb-search-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
  }
  .chev {
    color: var(--muted);
    margin-left: -4px;
  }
  .tag {
    font-size: 0.7143rem;
    flex: none;
  }
  .sb-empty-match {
    padding: 8px 12px;
    font-size: 0.7857rem;
  }
  .sb-pad {
    padding: 8px 10px;
  }
  .sb-skel {
    height: 36px;
    width: 100%;
  }
  .sb-note {
    font-size: 0.8571rem;
  }
</style>
