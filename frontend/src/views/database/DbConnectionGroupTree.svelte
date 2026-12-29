<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';
  import type { DatabaseInfo } from '../../modules/database/api';
  import DbConnectionDbTree from './DbConnectionDbTree.svelte';
  import DbConnectionGroupTree from './DbConnectionGroupTree.svelte';
  import { UNGROUPED_FOLDER_KEY, type ConnGroupMode, type ConnGroupNode } from './dbConnGrouping';

  interface Props {
    nodes: ConnGroupNode[];
    mode: ConnGroupMode;
    sshLabelById: Map<string, string>;
    selectedId: string;
    activeDatabase: string;
    serverDatabasesByConn: Record<string, DatabaseInfo[]>;
    expandedConns: Record<string, boolean>;
    loadingDbsByConn: Record<string, boolean>;
    pinnedDatabases: Record<string, boolean>;
    showSystemDbs: boolean;
    testingId: string;
    collapsedGroups: Record<string, boolean>;
    searchActive: boolean;
    onToggleGroupCollapse?: (key: string) => void;
    onPickConn: (id: string) => void;
    onTestConn: (c: DBConnection) => void;
    onConnMenu: (c: DBConnection) => UiMenuItem[];
    onToggleExpandConn?: (connId: string) => void;
    onSelectDatabase?: (connId: string, dbName: string) => void;
    onTogglePinDatabase?: (connId: string, dbName: string) => void;
    onNewDatabase?: (conn: DBConnection) => void;
    onDropDatabase?: (conn: DBConnection, dbName: string) => void;
  }

  let { nodes, ...rest }: Props = $props();

  const envTone = (e: string): 'ok' | 'warn' | 'err' => (e === 'production' ? 'err' : e === 'staging' ? 'warn' : 'ok');

  function toggleGroup(key: string) {
    if (!rest.searchActive) rest.onToggleGroupCollapse?.(key);
  }

  function handleGroupKeydown(e: KeyboardEvent, key: string) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      toggleGroup(key);
    }
  }
</script>

{#snippet connRow(c: DBConnection, depth: number)}
  {const open = $derived(Boolean(rest.expandedConns[c.id]))}
  {const sshLabel = $derived(c.sshHostId ? (rest.sshLabelById.get(c.sshHostId) ?? '') : '')}
  <div role="treeitem" aria-expanded={open} aria-selected={c.id === rest.selectedId}>
    <div
      class={['list-row conn-row', { 'sel-row': Boolean(c.id === rest.selectedId && !rest.activeDatabase) }]}
      style={depth > 0 ? `padding-left: ${6 + depth * 10}px` : undefined}
    >
      {#if rest.onToggleExpandConn}
        <button
          class="btn-icon sm chev"
          type="button"
          aria-label={`${open ? 'Collapse' : 'Expand'} ${c.label}`}
          aria-expanded={open}
          onclick={() => rest.onToggleExpandConn?.(c.id)}
        >
          <Icon name={open ? 'chevron-down' : 'chevron-right'} size={13} />
        </button>
      {/if}
      <button
        class="list-row-main"
        type="button"
        aria-pressed={c.id === rest.selectedId}
        onclick={() => rest.onPickConn(c.id)}
      >
        <span class="row-gap-sm min-w-0">
          <UiStatusDot tone={envTone(c.env)} title={`${c.env || 'local'}${c.readOnly ? ' · read-only' : ''}`} />
          <span class="list-row-title">{c.label}</span>
          {#if c.readOnly}<span class="tag mono muted">RO</span>{/if}
        </span>
        <span class="list-row-sub mono conn-sub">
          <span class="truncate">{c.engine}{c.engine === 'sqlite' ? '' : ` · ${c.host}:${c.port}`}</span>
          {#if c.sshHostId}
            <span class="ssh-tag" title={sshLabel ? `SSH tunnel via ${sshLabel}` : 'SSH tunnel'}>
              {sshLabel ? `SSH: ${sshLabel}` : 'SSH'}
            </span>
          {/if}
        </span>
      </button>
      <div class="row-hover-actions">
        <UiButton
          variant="icon"
          size="sm"
          icon="plug"
          disabled={rest.testingId === c.id}
          loading={rest.testingId === c.id}
          title={`Test ${c.label}`}
          ariaLabel={`Test connection ${c.label}`}
          onclick={() => rest.onTestConn(c)}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel={`Actions for ${c.label}`}
          items={rest.onConnMenu(c)}
        />
      </div>
    </div>
    {#if open}
      <DbConnectionDbTree
        conn={c}
        selectedId={rest.selectedId}
        activeDatabase={rest.activeDatabase}
        databases={rest.serverDatabasesByConn[c.id] ?? []}
        loading={Boolean(rest.loadingDbsByConn[c.id])}
        pinnedDatabases={rest.pinnedDatabases}
        showSystemDbs={rest.showSystemDbs}
        onPickConn={rest.onPickConn}
        onSelectDatabase={rest.onSelectDatabase}
        onTogglePinDatabase={rest.onTogglePinDatabase}
        onNewDatabase={rest.onNewDatabase}
        onDropDatabase={rest.onDropDatabase}
      />
    {/if}
  </div>
{/snippet}

{#each nodes as node (node.key)}
  {const hasHeader = $derived(node.label.length > 0)}
  {const isExpanded = $derived(!hasHeader || rest.searchActive || !rest.collapsedGroups[node.key])}
  {#if hasHeader}
    <div role="treeitem" aria-expanded={isExpanded} aria-selected="false">
      <button
        class="group-row"
        type="button"
        style={`padding-left: ${6 + node.depth * 14}px`}
        aria-expanded={isExpanded}
        aria-label={`${isExpanded ? 'Collapse' : 'Expand'} group ${node.label} (${node.totalCount})`}
        onclick={() => toggleGroup(node.key)}
        onkeydown={(e) => handleGroupKeydown(e, node.key)}
      >
        <Icon name={isExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
        {#if rest.mode === 'env' && node.env}
          <UiStatusDot tone={envTone(node.env)} title={`${node.label} environment`} />
        {:else}
          <Icon name={node.key === UNGROUPED_FOLDER_KEY ? 'layers' : 'folder'} size={13} />
        {/if}
        <span class="group-label truncate flex-1">{node.label}</span>
        <span class="group-count mono">{node.totalCount}</span>
      </button>

      {#if isExpanded}
        <div role="group">
          {#if node.children.length > 0}
            <DbConnectionGroupTree nodes={node.children} {...rest} />
          {/if}
          {#each node.conns as c (c.id)}
            {@render connRow(c, node.depth + 1)}
          {/each}
        </div>
      {/if}
    </div>
  {:else}
    {#each node.conns as c (c.id)}
      {@render connRow(c, 0)}
    {/each}
  {/if}
{/each}

<style>
  .group-row {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 100%;
    padding: 5px 10px 5px 6px;
    border: none;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--text-2);
    font-size: 0.7857rem;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
  }
  .group-row:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .group-row:focus-visible {
    outline: none;
    box-shadow: inset 0 0 0 2px var(--accent);
  }
  .group-label {
    min-width: 0;
  }
  .group-count {
    font-size: 0.7143rem;
    color: var(--muted);
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--surface);
    flex: none;
  }
  .chev {
    color: var(--muted);
    margin-left: -4px;
  }
  .tag {
    font-size: 0.7143rem;
    flex: none;
  }
  .conn-sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 5px;
    min-width: 0;
    white-space: normal;
  }
  .conn-row :global(.row-hover-actions) {
    display: none;
  }
  .conn-row:hover :global(.row-hover-actions),
  .conn-row:focus-within :global(.row-hover-actions),
  .conn-row.sel-row :global(.row-hover-actions) {
    display: inline-flex;
  }
  .ssh-tag {
    font-size: 0.7143rem;
    color: var(--accent);
    background: var(--accent-bg);
    border: 1px solid var(--accent-border);
    border-radius: var(--radius-xs);
    padding: 0 4px;
    max-width: 120px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex: none;
  }
</style>
