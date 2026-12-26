<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    form: DBConnection;
    editingId: string;
    password: string;
    engineItems: UiSelectItem[];
    existingFolders: string[];
    defaultPorts: Record<string, number>;
    tlsItems: UiSelectItem[];
    envItems: UiSelectItem[];
    onEngineChange: (nextEngine: string) => void;
    onEnvChange: (nextEnv: string) => void;
    onPickSQLiteFile: () => void;
    onPasswordChange: (val: string) => void;
  }

  let {
    form = $bindable(),
    editingId,
    password,
    engineItems,
    existingFolders,
    defaultPorts,
    tlsItems,
    envItems,
    onEngineChange,
    onEnvChange,
    onPickSQLiteFile,
    onPasswordChange,
  }: Props = $props();
</script>

<div class="form-grid-2">
  <UiFormField label="Label" forId="db-conn-label" required>
    <input id="db-conn-label" class="ui-input" placeholder="local-app" bind:value={form.label} />
  </UiFormField>
  <UiFormField label="Folder / Group" forId="db-conn-folder">
    <input
      id="db-conn-folder"
      class="ui-input"
      list="db-conn-folders"
      placeholder="e.g. Clients/Acme"
      value={form.folder ?? ''}
      oninput={(e) => (form.folder = (e.currentTarget as HTMLInputElement).value)}
    />
    <datalist id="db-conn-folders">
      {#each existingFolders as folder (folder)}
        <option value={folder}></option>
      {/each}
    </datalist>
  </UiFormField>
  <UiFormField label="Engine" forId="db-conn-engine">
    <UiSelect
      id="db-conn-engine"
      fullWidth
      mono
      ariaLabel="Database engine"
      items={engineItems}
      value={form.engine}
      onValueChange={onEngineChange}
    />
  </UiFormField>

  {#if form.engine === 'sqlite'}
    <UiFormField label="Environment" forId="db-conn-env-sqlite">
      <UiSelect
        id="db-conn-env-sqlite"
        fullWidth
        ariaLabel="Environment"
        items={envItems}
        value={form.env}
        onValueChange={onEnvChange}
      />
    </UiFormField>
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
        placeholder={String(defaultPorts[form.engine] ?? 5432)}
        bind:value={form.port}
      />
    </UiFormField>
    <UiFormField label="Username" forId="db-conn-user" required>
      <input
        id="db-conn-user"
        class="ui-input mono"
        placeholder={form.engine === 'mysql' || form.engine === 'mariadb'
          ? 'root'
          : form.engine === 'mssql'
            ? 'sa'
            : 'postgres'}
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
    <UiFormField label="TLS mode" forId="db-conn-tls">
      <UiSelect
        id="db-conn-tls"
        fullWidth
        mono
        ariaLabel="TLS mode"
        items={tlsItems}
        value={form.tlsMode || ''}
        onValueChange={(v) => (form.tlsMode = v)}
      />
    </UiFormField>
    {#if form.tlsMode === 'disable'}
      <div class="field-error span-2">Warning: TLS disabled. Credentials and query data travel in plaintext.</div>
    {/if}
    <UiFormField label="Environment" forId="db-conn-env">
      <UiSelect
        id="db-conn-env"
        fullWidth
        ariaLabel="Environment"
        items={envItems}
        value={form.env}
        onValueChange={onEnvChange}
      />
    </UiFormField>
  {/if}

  <div class="chk-wrap {form.engine === 'sqlite' ? 'span-2' : ''}">
    <label class="chk">
      <input type="checkbox" bind:checked={form.readOnly} />
      <span>Read-only</span>
    </label>
    {#if form.env === 'production' && form.readOnly}
      <span class="form-hint">Recommended default for production</span>
    {/if}
  </div>
  {#if form.env === 'production' && !form.readOnly}
    <div class="inline-banner warn span-2 banner-round" role="status">
      Production writes unlocked — destructive and batch operations still require confirmation.
    </div>
  {/if}
</div>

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
  }
  .chk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.9286rem;
    color: var(--text-2);
    cursor: pointer;
    width: fit-content;
  }
  .chk input {
    width: auto;
    margin: 0;
  }
  .banner-round {
    border-radius: var(--radius-md);
    flex-wrap: wrap;
  }
</style>
