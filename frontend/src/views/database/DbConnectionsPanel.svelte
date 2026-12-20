<script lang="ts">
  import Icon from '../../components/Icon.svelte';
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

  function badgeMeta(c: DBConnection): { cls: string; text: string } {
    if (c.env === 'production') {
      return { cls: 'red', text: c.readOnly ? 'prod · ro' : 'production' };
    }
    if (c.env === 'staging') {
      return { cls: 'warn', text: c.readOnly ? 'staging · ro' : 'staging' };
    }
    return { cls: c.readOnly ? 'off' : 'ok', text: c.readOnly ? 'local · ro' : c.env || 'local' };
  }

  function handleEngineChange() {
    if (form.engine === 'mysql' && (!form.port || form.port === 5432)) {
      form.port = 3306;
    } else if (form.engine === 'postgres' && (!form.port || form.port === 3306)) {
      form.port = 5432;
    }
  }
</script>

<section class="panel">
  <div class="panel-head">
    <span>Connections ({sqlConns.length})</span>
    <div class="head-actions">
      {#if sqlConns.length > 0}
        <button class="btn btn-sm" type="button" onclick={onToggleForm}>
          {formOpen ? 'Hide form' : '+ New connection'}
        </button>
      {:else}
        <span class="mono muted">SSH-tunneled ready</span>
      {/if}
    </div>
  </div>
  <div class="panel-body stack">
    {#if loading && sqlConns.length === 0}
      <div class="skel row-skel"></div>
      <div class="skel row-skel"></div>
    {:else if sqlConns.length === 0}
      <div class="muted" style="font-size:0.9286rem;">No saved connections yet. Add one below.</div>
    {:else}
      {#each sqlConns as c (c.id)}
        {@const badge = badgeMeta(c)}
        <div class="row-card" class:sel={c.id === selectedId}>
          <button class="row-main" type="button" aria-pressed={c.id === selectedId} onclick={() => onPickConn(c.id)}>
            <div class="row-title">
              <strong>{c.label}</strong>
              <span class="badge {badge.cls}">{badge.text}</span>
            </div>
            <div class="mono muted row-sub">
              {c.engine}{c.engine === 'sqlite' ? '' : ` · ${c.host}:${c.port}`}{c.sshHostId ? ' via SSH' : ''}
            </div>
          </button>
          <div class="row-actions">
            {#if onPopOutConn}
              <button
                class="btn btn-sm"
                type="button"
                title="Open in new window"
                aria-label={`Open connection ${c.label} in new window`}
                onclick={() => onPopOutConn(c)}
              >
                <Icon name="external" size={12} />
              </button>
            {/if}
            <button
              class="btn btn-sm"
              type="button"
              disabled={testingId === c.id}
              aria-label={`Test connection ${c.label}`}
              onclick={() => onTestConn(c)}
            >
              {testingId === c.id ? 'Testing…' : 'Test'}
            </button>
            <button
              class="btn btn-sm"
              type="button"
              aria-label={`Edit connection ${c.label}`}
              onclick={() => onEditConn(c)}
            >
              Edit
            </button>
            <button
              class="btn btn-sm btn-danger"
              type="button"
              aria-label={`Delete connection ${c.label}`}
              onclick={() => onDeleteConn(c)}
            >
              Delete
            </button>
          </div>
        </div>
      {/each}
    {/if}

    {#if formOpen || sqlConns.length === 0}
      <form
        class="form-grid"
        class:has-divider={sqlConns.length > 0}
        onsubmit={(e) => {
          e.preventDefault();
          onSave();
        }}
      >
        <div class="form-title">
          <span>{editingId ? 'Edit connection' : 'New connection'}</span>
          {#if editingId}
            <button class="btn btn-sm" type="button" onclick={onCancelEdit}>Cancel edit</button>
          {/if}
        </div>
        <label class="field">
          <span>Label</span>
          <input placeholder="local-app" bind:value={form.label} />
        </label>
        <label class="field">
          <span>Engine</span>
          <select bind:value={form.engine} onchange={handleEngineChange}>
            {#each engineOptions as eng (eng)}
              <option value={eng}>{eng}</option>
            {/each}
          </select>
        </label>
        {#if form.engine === 'sqlite'}
          <div class="field span-2">
            <label for="sqlite-file-path">SQLite file path</label>
            <div class="inline">
              <input
                id="sqlite-file-path"
                placeholder="C:\path\to\database.sqlite"
                style="flex:1;min-width:0;"
                bind:value={form.filePath}
              />
              <button class="btn btn-sm" type="button" onclick={onPickSQLiteFile}>Browse</button>
            </div>
          </div>
        {:else}
          <label class="field">
            <span>Host</span>
            <input placeholder="127.0.0.1" bind:value={form.host} />
          </label>
          <label class="field">
            <span>Port</span>
            <input
              type="number"
              min="1"
              max="65535"
              placeholder={form.engine === 'mysql' ? '3306' : '5432'}
              bind:value={form.port}
            />
          </label>
          <label class="field">
            <span>Username</span>
            <input placeholder={form.engine === 'mysql' ? 'root' : 'postgres'} bind:value={form.username} />
          </label>
          <label class="field">
            <span>Database</span>
            <input placeholder="app_dev" bind:value={form.databaseName} />
          </label>
          <label class="field">
            <span>Password (Keyring)</span>
            <input
              type="password"
              autocomplete="new-password"
              placeholder={editingId ? 'Leave blank to keep saved' : 'Stored in Keyring'}
              value={password}
              oninput={(e) => onPasswordChange((e.currentTarget as HTMLInputElement).value)}
            />
          </label>
          <label class="field">
            <span>SSH tunnel</span>
            <select bind:value={form.sshHostId}>
              <option value="">Direct (no SSH)</option>
              {#each sshHosts as h (h.id)}
                <option value={h.id}>SSH: {h.label}</option>
              {/each}
            </select>
          </label>
          <label class="field">
            <span>TLS mode</span>
            <select bind:value={form.tlsMode}>
              <option value="">Default (auto)</option>
              <option value="verify-full">verify-full</option>
              <option value="verify-ca">verify-ca</option>
              <option value="require">require</option>
              <option value="disable">disable</option>
            </select>
          </label>
          {#if form.tlsMode === 'disable'}
            <div class="err-inline span-2">Warning: TLS disabled — credentials and query data travel in plaintext.</div>
          {/if}
        {/if}
        <label class="field">
          <span>Environment</span>
          <select
            bind:value={form.env}
            onchange={() => {
              if (form.env === 'production') form.readOnly = true;
            }}
          >
            <option value="local">local</option>
            <option value="staging">staging</option>
            <option value="production">production</option>
          </select>
        </label>
        <div class="chk-wrap">
          <label class="chk">
            <input
              type="checkbox"
              checked={form.env === 'production' ? true : form.readOnly}
              disabled={form.env === 'production'}
              onchange={(e) => (form.readOnly = (e.currentTarget as HTMLInputElement).checked)}
            />
            Read-only
          </label>
          {#if form.env === 'production'}
            <span class="muted hint">Locked for production</span>
          {/if}
        </div>
        {#if formErr}<div class="err-inline span-2">{formErr}</div>{/if}
        <button class="btn btn-primary span-2" type="submit">
          {editingId ? 'Update connection' : 'Save connection'}
        </button>
      </form>
    {/if}
  </div>
</section>

<style>
  .head-actions {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    padding: var(--panel-pad);
  }
  .inline {
    display: flex;
    gap: var(--control-gap);
    min-width: 0;
  }
  .row-skel {
    height: 58px;
    width: 100%;
  }
  .form-grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: var(--control-gap);
  }
  .form-grid.has-divider {
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  .form-title {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .span-2 {
    grid-column: 1 / -1;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
    color: var(--text-2);
    min-width: 0;
  }
  .err-inline {
    font-size: 0.8571rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  input,
  select {
    min-width: 0;
    width: 100%;
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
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
  }
  .chk input {
    width: auto;
  }
  .hint {
    font-size: 0.7857rem;
  }
  .row-card {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    min-width: 0;
  }
  .row-card.sel {
    border-color: var(--accent);
    background: var(--accent-bg);
  }
  .row-main {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 2px;
    text-align: left;
    min-width: 0;
  }
  .row-title {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-width: 0;
  }
  .row-title strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .row-title .badge {
    flex: none;
    white-space: nowrap;
  }
  .row-sub {
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .row-actions {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
</style>
