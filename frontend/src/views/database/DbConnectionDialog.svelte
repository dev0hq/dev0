<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { DBConnection, SSHHost } from '../../lib/types';

  interface Props {
    open: boolean;
    editingId: string;
    form: DBConnection;
    password: string;
    formErr: string;
    engines: string[];
    sshHosts: SSHHost[];
    onClose: () => void;
    onPickSQLiteFile: () => void;
    onPasswordChange: (val: string) => void;
    onSave: () => void;
  }

  let {
    open,
    editingId,
    form = $bindable(),
    password,
    formErr,
    engines,
    sshHosts,
    onClose,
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
</script>

<UiDialog {open} {onClose} title={editingId ? 'Edit connection' : 'New connection'} width="540px">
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
        <UiFormField label="Database" forId="db-conn-name" hint="Leave blank to browse all databases on this server">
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
          <div class="field-error span-2">Warning: TLS disabled. Credentials and query data travel in plaintext.</div>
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
      <UiButton onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit">
        {editingId ? 'Update connection' : 'Save connection'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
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
