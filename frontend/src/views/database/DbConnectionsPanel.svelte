<script lang="ts">
  import type { DBConnection, SSHHost } from '../../lib/types';

  interface Props {
    sqlConns: DBConnection[];
    sshHosts: SSHHost[];
    selectedId: string;
    form: DBConnection;
    password: string;
    formErr: string;
    onPickConn: (id: string) => void;
    onPickSQLiteFile: () => void;
    onPasswordChange: (val: string) => void;
    onSave: () => void;
  }

  let {
    sqlConns,
    sshHosts,
    selectedId,
    form = $bindable(),
    password,
    formErr,
    onPickConn,
    onPickSQLiteFile,
    onPasswordChange,
    onSave,
  }: Props = $props();
</script>

<section class="panel">
  <div class="panel-head"><span>Connections ({sqlConns.length})</span><span class="mono muted">SSH-tunneled ready</span></div>
  <div class="panel-body stack">
    {#each sqlConns as c (c.id)}
      <button class="row-card" class:sel={c.id === selectedId} type="button" onclick={() => onPickConn(c.id)}>
        <span><strong>{c.label}</strong><div class="mono muted">{c.engine}{c.sshHostId ? ' via SSH' : ''}</div></span>
        <span class="badge {c.env === 'production' ? 'red' : 'ok'}">{c.readOnly ? 'ro' : c.env}</span>
      </button>
    {/each}
    <div class="form-grid">
      <label class="field"><span>Label</span><input placeholder="local-app" bind:value={form.label} /></label>
      <label class="field">
        <span>Engine</span>
        <select bind:value={form.engine}>
          <option value="sqlite">sqlite</option>
          <option value="mysql">mysql</option>
          <option value="postgres">postgres</option>
        </select>
      </label>
      {#if form.engine === 'sqlite'}
        <div class="field" style="grid-column:1 / 3;">
          <span>SQLite file path</span>
          <div class="inline">
            <input placeholder="C:\path\to\database.sqlite" style="flex:1;min-width:0;" bind:value={form.filePath} />
            <button class="btn btn-sm" type="button" onclick={onPickSQLiteFile}>Browse</button>
          </div>
        </div>
      {:else}
        <label class="field"><span>Host</span><input placeholder="127.0.0.1" bind:value={form.host} /></label>
        <label class="field"><span>Port</span><input type="number" placeholder="5432" bind:value={form.port} /></label>
        <label class="field"><span>Username</span><input placeholder="root" bind:value={form.username} /></label>
        <label class="field"><span>Database</span><input placeholder="app_dev" bind:value={form.databaseName} /></label>
        <label class="field"><span>Password (Keyring)</span><input type="password" placeholder="Stored in Keyring" value={password} oninput={(e) => onPasswordChange((e.currentTarget as HTMLInputElement).value)} /></label>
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
          <div class="err-inline" style="grid-column:1 / 3;">Warning: TLS disabled — credentials and query data travel in plaintext.</div>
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
      <label class="chk" style="align-self:end;padding-bottom:8px;"><input type="checkbox" bind:checked={form.readOnly} /> Read-only</label>
      {#if formErr}<div class="err-inline" style="grid-column:1 / 3;">{formErr}</div>{/if}
      <button class="btn btn-primary" style="grid-column:1 / 3;" type="button" onclick={onSave}>Save connection</button>
    </div>
  </div>
</section>

<style>
  .stack { display: flex; flex-direction: column; gap: 8px; }
  .inline { display: flex; gap: 8px; }
  .form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; padding-top: 10px; border-top: 1px solid var(--border); }
  .field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-2); }
  .err-inline { font-size: 12px; color: var(--red); }
  input, select { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .chk { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text-2); }
  .row-card { width: 100%; display: flex; justify-content: space-between; align-items: center; padding: 8px 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); text-align: left; }
  .row-card.sel { border-color: var(--accent); background: var(--accent-bg); }
</style>
