<script lang="ts">
  import { UiButton, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { ConnectionTestResult, DBConnection, SSHHost } from '../../lib/types';
  import type { DatabaseInfo, DiscoveredDBSource } from '../../modules/database/api';
  import type { PluginInfo } from '../../modules/plugins/api';
  import DbConnectionDialog from './DbConnectionDialog.svelte';
  import DbConnectionGroupTree from './DbConnectionGroupTree.svelte';
  import DbConnectionsHeader from './DbConnectionsHeader.svelte';
  import { buildConnGroupTree, filterConnections, type ConnGroupMode } from './dbConnGrouping';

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
    connGroupMode?: ConnGroupMode;
    collapsedGroups?: Record<string, boolean>;
    existingFolders?: string[];
    onSetConnGroupMode?: (m: ConnGroupMode) => void;
    onToggleGroupCollapse?: (key: string) => void;
    onTestConnDraft?: (form: DBConnection, password: string) => Promise<ConnectionTestResult>;
    onSshHostCreated?: (host: SSHHost) => void;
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
    connGroupMode,
    collapsedGroups,
    existingFolders = [],
    onSetConnGroupMode,
    onToggleGroupCollapse,
    onTestConnDraft,
    onSshHostCreated,
  }: Props = $props();

  let connFilter = $state('');
  let localGroupMode = $state<ConnGroupMode>('folder');
  let localCollapsedGroups = $state.raw<Record<string, boolean>>({});
  const effectiveGroupMode = $derived(connGroupMode ?? localGroupMode);
  const effectiveCollapsedGroups = $derived(collapsedGroups ?? localCollapsedGroups);
  const q = $derived(connFilter.trim().toLowerCase());
  const sshLabelById = $derived(new Map(sshHosts.map((h) => [h.id, h.label])));
  const filteredConns = $derived(filterConnections(sqlConns, connFilter, sshLabelById));
  const groupTree = $derived(buildConnGroupTree(filteredConns, effectiveGroupMode));
  const totalCount = $derived(sqlConns.length + pluginDrivers.length + unifiedSources.length);
  const envTone = (e: string): 'ok' | 'warn' | 'err' => (e === 'production' ? 'err' : e === 'staging' ? 'warn' : 'ok');

  function setGroupMode(mode: ConnGroupMode) {
    if (onSetConnGroupMode) onSetConnGroupMode(mode);
    else localGroupMode = mode;
  }

  function toggleGroupCollapse(key: string) {
    if (onToggleGroupCollapse) {
      onToggleGroupCollapse(key);
      return;
    }
    const next = { ...localCollapsedGroups };
    if (next[key]) delete next[key];
    else next[key] = true;
    localCollapsedGroups = next;
  }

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
  <DbConnectionsHeader
    {totalCount}
    {effectiveGroupMode}
    {showSystemDbs}
    bind:connFilter
    onSetGroupMode={setGroupMode}
    {onToggleShowSystemDbs}
    onAddConnection={() => {
      if (editingId) onCancelEdit();
      onToggleForm();
    }}
  />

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
      <DbConnectionGroupTree
        nodes={groupTree}
        mode={effectiveGroupMode}
        {sshLabelById}
        {selectedId}
        {activeDatabase}
        {serverDatabasesByConn}
        {expandedConns}
        {loadingDbsByConn}
        {pinnedDatabases}
        {showSystemDbs}
        {testingId}
        collapsedGroups={effectiveCollapsedGroups}
        searchActive={Boolean(q)}
        onToggleGroupCollapse={toggleGroupCollapse}
        {onPickConn}
        {onTestConn}
        onConnMenu={connMenu}
        {onToggleExpandConn}
        {onSelectDatabase}
        {onTogglePinDatabase}
        {onNewDatabase}
        {onDropDatabase}
      />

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
  {existingFolders}
  onClose={closeDialog}
  {onPickSQLiteFile}
  {onPasswordChange}
  {onSave}
  {onTestConnDraft}
  {onSshHostCreated}
/>

<style>
  .db-conns-section {
    display: flex;
    flex-direction: column;
    flex: 1;
    height: 100%;
    min-height: 0;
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
