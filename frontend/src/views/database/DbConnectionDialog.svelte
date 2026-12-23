<script lang="ts">
  import { untrack } from 'svelte';
  import {
    UiButton,
    UiDialog,
    UiFormField,
    UiSelect,
    UiStatusDot,
    UiTabs,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import type { ConnectionTestResult, DBConnection, SSHHost } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';
  import { sshApi } from '../../modules/ssh/api';
  import { parseTofuError, type TofuPayload } from '../ssh/sshHelpers';
  import DbConnectionSshTab from './DbConnectionSshTab.svelte';

  interface Props {
    open: boolean;
    editingId: string;
    form: DBConnection;
    password: string;
    formErr: string;
    engines: string[];
    sshHosts: SSHHost[];
    existingFolders?: string[];
    onClose: () => void;
    onPickSQLiteFile: () => void;
    onPasswordChange: (val: string) => void;
    onSave: () => void;
    onTestConnDraft?: (form: DBConnection, password: string) => Promise<ConnectionTestResult>;
    onSshHostCreated?: (host: SSHHost) => void;
  }

  let {
    open,
    editingId,
    form = $bindable(),
    password,
    formErr,
    engines,
    sshHosts,
    existingFolders = [],
    onClose,
    onPickSQLiteFile,
    onPasswordChange,
    onSave,
    onTestConnDraft,
    onSshHostCreated,
  }: Props = $props();

  type TestState = { kind: 'ok' | 'err'; text: string; tofu?: TofuPayload | null };

  const TLS_ITEMS: UiSelectItem[] = ['', 'verify-full', 'verify-ca', 'require', 'disable'].map((v) => ({
    value: v,
    label: v || 'Default (auto)',
  }));
  const ENV_ITEMS: UiSelectItem[] = ['local', 'staging', 'production'].map((v) => ({ value: v, label: v }));

  let activeTab = $state<'general' | 'ssh'>('general');
  let testing = $state(false);
  let trusting = $state(false);
  let testState = $state<TestState | null>(null);
  let localSshHosts = $state<SSHHost[]>([]);
  let lastOpen = false;

  $effect(() => {
    const isOpen = open;
    untrack(() => {
      if (isOpen !== lastOpen) {
        lastOpen = isOpen;
        activeTab = 'general';
        testing = false;
        trusting = false;
        testState = null;
        localSshHosts = [];
      }
    });
  });

  const allSshHosts = $derived.by(() => {
    if (localSshHosts.length === 0) return sshHosts;
    const seen = new Set(sshHosts.map((h) => h.id));
    return [...sshHosts, ...localSshHosts.filter((h) => !seen.has(h.id))];
  });
  const attachedSsh = $derived(
    form.engine !== 'sqlite' && form.sshHostId ? (allSshHosts.find((h) => h.id === form.sshHostId) ?? null) : null,
  );
  const tabItems = $derived<UiTabItem[]>([
    { id: 'general', label: 'General', icon: 'database' },
    {
      id: 'ssh',
      label: 'SSH Tunnel',
      icon: 'ssh',
      count: form.engine !== 'sqlite' && form.sshHostId ? 'SSH' : undefined,
      title: attachedSsh ? `SSH tunnel via ${attachedSsh.label}` : 'SSH tunnel settings',
    },
  ]);
  const DEFAULT_PORTS: Record<string, number> = { mysql: 3306, mariadb: 3306, postgres: 5432, mssql: 1433 };
  const DEFAULT_PORT_SET = new Set([0, 3306, 5432, 1433]);
  const engineItems = $derived<UiSelectItem[]>(
    (engines.filter((e) => e !== 'redis').length
      ? engines.filter((e) => e !== 'redis')
      : ['mysql', 'mariadb', 'postgres', 'mssql', 'sqlite']
    ).map((e) => ({ value: e, label: e })),
  );
  const canTest = $derived(
    !testing && !trusting && Boolean(form.engine === 'sqlite' ? form.filePath.trim() : form.host.trim()),
  );

  function handleEngineChange(nextEngine: string) {
    form.engine = nextEngine;
    testState = null;
    if (DEFAULT_PORTS[nextEngine] && DEFAULT_PORT_SET.has(Number(form.port) || 0)) {
      form.port = DEFAULT_PORTS[nextEngine];
    }
  }
  function handleEnvChange(nextEnv: string) {
    form.env = nextEnv as DBConnection['env'];
    if (nextEnv === 'production') form.readOnly = true;
  }
  function handleSshHostCreated(host: SSHHost) {
    if (!localSshHosts.some((h) => h.id === host.id)) localSshHosts = [...localSshHosts, host];
    form.sshHostId = host.id;
    onSshHostCreated?.(host);
  }
  function formatTestError(raw: unknown): TestState {
    const msg = raw instanceof Error ? raw.message : String(raw);
    const tofu = parseTofuError(msg);
    if (!tofu) return { kind: 'err', text: msg };
    return {
      kind: 'err',
      text: `Host key verification required for ${tofu.host} (${tofu.keyType} ${tofu.fingerprint}).`,
      tofu,
    };
  }
  async function runDraftTest() {
    if (!canTest) return;
    testing = true;
    testState = null;
    const payload: DBConnection = { ...form, folder: (form.folder ?? '').trim() };
    try {
      const res = onTestConnDraft
        ? await onTestConnDraft(payload, password)
        : await databaseApi.testDBConnectionDraft(payload, password);
      if (res.ok) {
        const sshLabel = res.viaSsh ? allSshHosts.find((h) => h.id === form.sshHostId)?.label : '';
        const parts = [
          `Connected in ${res.latencyMs} ms`,
          res.serverVersion || '',
          res.viaSsh ? (sshLabel ? `via SSH: ${sshLabel}` : 'via SSH') : '',
          res.tlsActive ? 'TLS' : '',
        ].filter(Boolean);
        testState = { kind: 'ok', text: parts.join(' · ') };
      } else {
        testState = formatTestError(res.message || 'Connection failed');
      }
    } catch (err) {
      testState = formatTestError(err);
    } finally {
      testing = false;
    }
  }
  async function trustAndRetry(challengeId: string) {
    if (trusting) return;
    trusting = true;
    try {
      await sshApi.trustSSHHostChallenge(challengeId);
    } catch (err) {
      testState = formatTestError(err);
      trusting = false;
      return;
    }
    trusting = false;
    await runDraftTest();
  }
</script>

<UiDialog {open} {onClose} title={editingId ? 'Edit connection' : 'New connection'} width="580px">
  <form
    class="stack conn-dialog-form"
    onsubmit={(e) => {
      e.preventDefault();
      onSave();
    }}
  >
    <div class="conn-dialog-tabs">
      <UiTabs
        items={tabItems}
        value={activeTab}
        variant="underline"
        size="sm"
        ariaLabel="Connection settings tabs"
        onValueChange={(v) => (activeTab = v as 'general' | 'ssh')}
      />
    </div>

    <div role="tabpanel" aria-label="General settings" hidden={activeTab !== 'general'}>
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
            onValueChange={handleEngineChange}
          />
        </UiFormField>

        {#if form.engine === 'sqlite'}
          <UiFormField label="Environment" forId="db-conn-env-sqlite">
            <UiSelect
              id="db-conn-env-sqlite"
              fullWidth
              ariaLabel="Environment"
              items={ENV_ITEMS}
              value={form.env}
              onValueChange={handleEnvChange}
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
              placeholder={String(DEFAULT_PORTS[form.engine] ?? 5432)}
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
              items={TLS_ITEMS}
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
              items={ENV_ITEMS}
              value={form.env}
              onValueChange={handleEnvChange}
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
    </div>

    <div role="tabpanel" aria-label="SSH Tunnel settings" hidden={activeTab !== 'ssh'}>
      <DbConnectionSshTab
        engine={form.engine}
        sshHostId={form.sshHostId}
        sshHosts={allSshHosts}
        onSelectSshHost={(id) => (form.sshHostId = id)}
        onSshHostCreated={handleSshHostCreated}
      />
    </div>

    {#if formErr}<div class="field-error" role="alert">{formErr}</div>{/if}

    {#if testState}
      <div
        class="inline-banner {testState.kind} banner-round test-banner"
        role={testState.kind === 'err' ? 'alert' : 'status'}
      >
        <span class="test-banner-msg">
          <UiStatusDot tone={testState.kind === 'ok' ? 'ok' : 'err'} /><span>{testState.text}</span>
        </span>
        {#if testState.tofu}
          <UiButton
            size="sm"
            loading={trusting}
            onclick={() => testState?.tofu && trustAndRetry(testState.tofu.challengeId)}
          >
            Trust host key &amp; retry
          </UiButton>
        {/if}
      </div>
    {/if}

    <div class="form-actions conn-footer">
      <UiButton loading={testing} disabled={!canTest} onclick={runDraftTest}>
        {testing ? 'Testing…' : 'Test connection'}
      </UiButton>
      <div class="row-gap-sm">
        <UiButton onclick={onClose}>Cancel</UiButton>
        <UiButton variant="primary" type="submit">{editingId ? 'Update connection' : 'Save connection'}</UiButton>
      </div>
    </div>
  </form>
</UiDialog>

<style>
  .conn-dialog-form {
    gap: 12px;
  }
  .conn-dialog-tabs :global(.ui-tabs-root),
  .conn-dialog-tabs :global(.ui-tabs-list) {
    width: 100%;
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
  .test-banner-msg {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    word-break: break-word;
  }
  .conn-footer {
    justify-content: space-between;
  }
</style>
