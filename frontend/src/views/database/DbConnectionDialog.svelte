<script lang="ts">
  import { untrack } from 'svelte';
  import { UiButton, UiDialog, UiStatusDot, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import type { ConnectionTestResult, DBConnection, SSHHost } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';
  import { sshApi } from '../../modules/ssh/api';
  import { parseTofuError, type TofuPayload } from '../ssh/sshHelpers';
  import DbConnectionGeneralTab from './DbConnectionGeneralTab.svelte';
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
      <DbConnectionGeneralTab
        bind:form
        {editingId}
        {password}
        {engineItems}
        {existingFolders}
        defaultPorts={DEFAULT_PORTS}
        tlsItems={TLS_ITEMS}
        envItems={ENV_ITEMS}
        onEngineChange={handleEngineChange}
        onEnvChange={handleEnvChange}
        {onPickSQLiteFile}
        {onPasswordChange}
      />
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
