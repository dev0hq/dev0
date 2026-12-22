<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { DBConnection, SSHHost } from '../../lib/types';
  import type { DiscoveredDBSource } from '../../modules/database/api';
  import type { PluginInfo } from '../../modules/plugins/api';
  import DbConnectionDialog from './DbConnectionDialog.svelte';

  interface Props {
    sqlConns: DBConnection[];
    sshHosts: SSHHost[];
    engines: string[];
    pluginDrivers?: PluginInfo[];
    unifiedSources?: DiscoveredDBSource[];
    selectedId: string;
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
  }

  let {
    sqlConns,
    sshHosts,
    engines,
    pluginDrivers = [],
    unifiedSources = [],
    selectedId,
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
  }: Props = $props();

  const totalCount = $derived(sqlConns.length + pluginDrivers.length + unifiedSources.length);

  function envTone(env: string): 'ok' | 'warn' | 'err' {
    if (env === 'production') return 'err';
    if (env === 'staging') return 'warn';
    return 'ok';
  }

  function envLabel(c: DBConnection): string {
    const base = c.env === 'production' ? 'production' : c.env === 'staging' ? 'staging' : c.env || 'local';
    return c.readOnly ? `${base} · read-only` : base;
  }

  function closeDialog() {
    if (editingId) onCancelEdit();
    if (formOpen) onToggleForm();
  }

  function menuItemsFor(c: DBConnection): UiMenuItem[] {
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
    if (onPopOutConn) {
      items.push({ id: 'popout', label: 'Open in window', icon: 'external', onSelect: () => onPopOutConn(c) });
    }
    items.push(
      { kind: 'separator', id: 'sep-danger' },
      { id: 'delete', label: 'Delete', icon: 'trash', danger: true, onSelect: () => onDeleteConn(c) },
    );
    return items;
  }
</script>

<div class="db-conns-section">
  <div class="wb-sidebar-head">
    <span class="sidebar-title">Connections</span>
    <span class="mono muted sidebar-count">{totalCount}</span>
    <span class="flex-1"></span>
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

  <div class="conn-list">
    {#if loading && totalCount === 0}
      <div class="conn-skel-wrap">
        <div class="skel conn-skel"></div>
        <div class="skel conn-skel"></div>
      </div>
    {:else if totalCount === 0}
      <div class="sidebar-empty">
        <span class="muted">No connections</span>
        <UiButton size="sm" icon="plus" onclick={onToggleForm}>Add</UiButton>
      </div>
    {:else}
      {#each sqlConns as c (c.id)}
        <div class="list-row conn-row" class:sel-row={c.id === selectedId}>
          <button
            class="list-row-main conn-btn"
            type="button"
            aria-pressed={c.id === selectedId}
            onclick={() => onPickConn(c.id)}
          >
            <div class="conn-title-line">
              <UiStatusDot tone={envTone(c.env)} title={envLabel(c)} />
              <span class="list-row-title">{c.label}</span>
              {#if c.readOnly}
                <span class="ro-tag mono">RO</span>
              {/if}
            </div>
            <div class="list-row-sub mono">
              {c.engine}{c.engine === 'sqlite' ? '' : ` · ${c.host}:${c.port}`}{c.sshHostId ? ' · SSH' : ''}
            </div>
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
              items={menuItemsFor(c)}
            />
          </div>
        </div>
      {/each}

      {#each pluginDrivers as pl (pl.manifest.id)}
        <div class="list-row conn-row">
          <button class="list-row-main conn-btn" type="button" onclick={() => onOpenPluginDb?.(pl)}>
            <div class="conn-title-line">
              <UiStatusDot tone={pl.running ? 'ok' : 'warn'} title="db:driver plugin" />
              <span class="list-row-title">{pl.manifest.name || pl.manifest.id}</span>
              <span class="src-tag mono">plugin</span>
            </div>
            <div class="list-row-sub mono">db:driver · {pl.manifest.id}</div>
          </button>
        </div>
      {/each}

      {#each unifiedSources as src (src.id)}
        <div class="list-row conn-row">
          <button
            class="list-row-main conn-btn"
            type="button"
            title={`Configure ${src.kind} DB "${src.label}"`}
            onclick={() => onAdoptUnifiedSource?.(src)}
          >
            <div class="conn-title-line">
              <UiStatusDot tone={envTone(src.env)} title={`${src.kind} (${src.env})`} />
              <span class="list-row-title">{src.label}</span>
              <span class="src-tag mono">{src.kind}</span>
            </div>
            <div class="list-row-sub mono">
              {src.engine} · {src.host}:{src.port}
            </div>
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
    min-height: 0;
    flex: 0 1 auto;
    max-height: 44%;
    border-bottom: 1px solid var(--border);
  }
  .sidebar-title,
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .sidebar-title {
    font-weight: 600;
    color: var(--muted);
  }
  .conn-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .conn-row:last-child {
    border-bottom: none;
  }
  .conn-btn {
    cursor: pointer;
    background: transparent;
    border: none;
    padding: 0;
    color: inherit;
  }
  .conn-title-line {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .ro-tag,
  .src-tag {
    font-size: 0.7143rem;
    color: var(--muted);
    flex: none;
  }
  .conn-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
  }
  .conn-skel {
    height: 36px;
    width: 100%;
  }
  .sidebar-empty {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 10px 12px;
    font-size: 0.8571rem;
  }
</style>
