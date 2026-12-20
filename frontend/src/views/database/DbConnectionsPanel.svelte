<script lang="ts">
  import {
    UiButton,
    UiDialog,
    UiDropdownMenu,
    UiFormField,
    UiSelect,
    UiStatusDot,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import type { DBConnection, SSHHost } from '../../lib/types';

  interface Props {
    sqlConns: DBConnection[];
    sshHosts: SSHHost[];
    engines: string[];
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
  }

  let {
    sqlConns,
    sshHosts,
    engines,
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
  }: Props = $props();

  const engineOptions = $derived.by(() => {
    const filtered = engines.filter((e) => e !== 'redis');
    return filtered.length > 0 ? filtered : ['mysql', 'postgres', 'sqlite'];
  });

  const engineItems = $derived<UiSelectItem[]>(engineOptions.map((eng) => ({ value: eng, label: eng })));

  const sshItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Direct (no SSH)' },
    ...sshHosts.map((h) => ({ value: h.id, label: `SSH: ${h.label}` })),
  ]);

  const TLS_ITEMS: UiSelectItem[] = [
    { value: '', label: 'Default (auto)' },
    { value: 'verify-full', label: 'verify-full' },
    { value: 'verify-ca', label: 'verify-ca' },
    { value: 'require', label: 'require' },
    { value: 'disable', label: 'disable' },
  ];

  const ENV_ITEMS: UiSelectItem[] = [
    { value: 'local', label: 'local' },
    { value: 'staging', label: 'staging' },
    { value: 'production', label: 'production' },
  ];

  function envTone(c: DBConnection): 'ok' | 'warn' | 'err' {
    if (c.env === 'production') return 'err';
    if (c.env === 'staging') return 'warn';
    return 'ok';
  }

  function envLabel(c: DBConnection): string {
    const base = c.env === 'production' ? 'production' : c.env === 'staging' ? 'staging' : c.env || 'local';
    return c.readOnly ? `${base} · read-only` : base;
  }

  function handleEngineChange(nextEngine: string) {
    form.engine = nextEngine;
    if (nextEngine === 'mysql' && (!form.port || form.port === 5432)) {
      form.port = 3306;
    } else if (nextEngine === 'postgres' && (!form.port || form.port === 3306)) {
      form.port = 5432;
    }
  }

  function handleEnvChange(nextEnv: string) {
    form.env = nextEnv as DBConnection['env'];
    if (nextEnv === 'production') form.readOnly = true;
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
      {
        id: 'edit',
        label: 'Edit',
        icon: 'edit',
        onSelect: () => onEditConn(c),
      },
    ];
    if (onPopOutConn) {
      items.push({
        id: 'popout',
        label: 'Open in window',
        icon: 'external',
        onSelect: () => onPopOutConn(c),
      });
    }
    items.push(
      { kind: 'separator', id: 'sep-danger' },
      {
        id: 'delete',
        label: 'Delete',
        icon: 'trash',
        danger: true,
        onSelect: () => onDeleteConn(c),
      },
    );
    return items;
  }
</script>

<div class="db-conns-section">
  <div class="wb-sidebar-head">
    <span class="sidebar-title">Connections</span>
    <span class="mono muted sidebar-count">{sqlConns.length}</span>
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
    {#if loading && sqlConns.length === 0}
      <div class="conn-skel-wrap">
        <div class="skel conn-skel"></div>
        <div class="skel conn-skel"></div>
      </div>
    {:else if sqlConns.length === 0}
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
              <UiStatusDot tone={envTone(c)} title={envLabel(c)} />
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
    {/if}
  </div>
</div>

<UiDialog open={formOpen} onClose={closeDialog} title={editingId ? 'Edit connection' : 'New connection'} width="540px">
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      onSave();
    }}
  >
    <div class="form-grid-2">
      <UiFormField label="Label" forId="db-conn-label" required>
        <input id="db-conn-label" class="ui-input" placeholder="local-app" bind:value={form.label} />
      </UiFormField>
      <UiFormField label="Engine" forId="db-conn-engine">
        <UiSelect
          id="db-conn-engine"
          fullWidth
          mono
          ariaLabel="Database engine"
          items={engineItems}
          value={form.engine}
          onValueChange={handleEngineChange}
        />
      </UiFormField>

      {#if form.engine === 'sqlite'}
        <div class="span-2">
          <UiFormField label="SQLite file path" forId="sqlite-file-path" required>
            <div class="row-gap-sm">
              <input
                id="sqlite-file-path"
                class="ui-input mono flex-1"
                placeholder="C:\path\to\database.sqlite"
                bind:value={form.filePath}
              />
              <UiButton onclick={onPickSQLiteFile}>Browse</UiButton>
            </div>
          </UiFormField>
        </div>
      {:else}
        <UiFormField label="Host" forId="db-conn-host" required>
          <input id="db-conn-host" class="ui-input mono" placeholder="127.0.0.1" bind:value={form.host} />
        </UiFormField>
        <UiFormField label="Port" forId="db-conn-port" required>
          <input
            id="db-conn-port"
            class="ui-input mono"
            type="number"
            min="1"
            max="65535"
            placeholder={form.engine === 'mysql' ? '3306' : '5432'}
            bind:value={form.port}
          />
        </UiFormField>
        <UiFormField label="Username" forId="db-conn-user" required>
          <input
            id="db-conn-user"
            class="ui-input mono"
            placeholder={form.engine === 'mysql' ? 'root' : 'postgres'}
            bind:value={form.username}
          />
        </UiFormField>
        <UiFormField label="Database" forId="db-conn-name" required>
          <input id="db-conn-name" class="ui-input mono" placeholder="app_dev" bind:value={form.databaseName} />
        </UiFormField>
        <UiFormField label="Password (Keyring)" forId="db-conn-pass">
          <input
            id="db-conn-pass"
            class="ui-input"
            type="password"
            autocomplete="new-password"
            placeholder={editingId ? 'Leave blank to keep saved' : 'Stored in Keyring'}
            value={password}
            oninput={(e) => onPasswordChange((e.currentTarget as HTMLInputElement).value)}
          />
        </UiFormField>
        <UiFormField label="SSH tunnel" forId="db-conn-ssh">
          <UiSelect
            id="db-conn-ssh"
            fullWidth
            ariaLabel="SSH tunnel"
            items={sshItems}
            value={form.sshHostId}
            onValueChange={(v) => (form.sshHostId = v)}
          />
        </UiFormField>
        <UiFormField label="TLS mode" forId="db-conn-tls">
          <UiSelect
            id="db-conn-tls"
            fullWidth
            mono
            ariaLabel="TLS mode"
            items={TLS_ITEMS}
            value={form.tlsMode || ''}
            onValueChange={(v) => (form.tlsMode = v)}
          />
        </UiFormField>
        {#if form.tlsMode === 'disable'}
          <div class="field-error span-2">Warning: TLS disabled — credentials and query data travel in plaintext.</div>
        {/if}
      {/if}

      <UiFormField label="Environment" forId="db-conn-env">
        <UiSelect
          id="db-conn-env"
          fullWidth
          ariaLabel="Environment"
          items={ENV_ITEMS}
          value={form.env}
          onValueChange={handleEnvChange}
        />
      </UiFormField>

      <div class="chk-wrap">
        <label class="chk">
          <input
            type="checkbox"
            checked={form.env === 'production' ? true : form.readOnly}
            disabled={form.env === 'production'}
            onchange={(e) => (form.readOnly = (e.currentTarget as HTMLInputElement).checked)}
          />
          <span>Read-only</span>
        </label>
        {#if form.env === 'production'}
          <span class="form-hint">Locked for production</span>
        {/if}
      </div>
    </div>

    {#if formErr}
      <div class="field-error" role="alert">{formErr}</div>
    {/if}

    <div class="form-actions">
      <UiButton onclick={closeDialog}>Cancel</UiButton>
      <UiButton variant="primary" type="submit">
        {editingId ? 'Update connection' : 'Save connection'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .db-conns-section {
    display: flex;
    flex-direction: column;
    min-height: 0;
    flex: 0 1 auto;
    max-height: 44%;
    border-bottom: 1px solid var(--border);
  }
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--muted);
  }
  .sidebar-count {
    font-size: 0.7857rem;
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
  .ro-tag {
    font-size: 0.7857rem;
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
  .span-2 {
    grid-column: 1 / -1;
  }
  .chk-wrap {
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    gap: 2px;
    padding-bottom: 4px;
    min-width: 0;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.9286rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .chk input {
    width: auto;
    margin: 0;
  }
</style>
