<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiFormField, UiSelect, UiStatusDot, UiTabs, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { SSHHost } from '../../lib/types';
  import { sshApi } from '../../modules/ssh/api';

  type SshMode = 'direct' | 'saved' | 'create';
  interface Props {
    engine: string;
    sshHostId: string;
    sshHosts: SSHHost[];
    onSelectSshHost: (id: string) => void;
    onSshHostCreated?: (host: SSHHost) => void;
  }

  let { engine, sshHostId, sshHosts, onSelectSshHost, onSshHostCreated }: Props = $props();

  const NO_JUMP = '__none__';
  const MODE_ITEMS = [
    { id: 'direct', label: 'Direct (no SSH)' },
    { id: 'saved', label: 'Saved SSH host' },
    { id: 'create', label: 'Create & attach' },
  ];
  const AUTH_LABELS: Record<string, string> = {
    key: 'SSH private key',
    agent: 'SSH Agent',
    fido2: 'FIDO2 (sk-*)',
    password: 'Password',
  };
  const AUTH_ITEMS: UiSelectItem[] = Object.entries(AUTH_LABELS).map(([value, label]) => ({ value, label }));
  const ENV_ITEMS: UiSelectItem[] = ['local', 'staging', 'production'].map((v) => ({ value: v, label: v }));
  const freshDraft = () => ({
    label: '',
    host: '',
    port: '22',
    username: '',
    authType: 'key',
    keyPath: '',
    secret: '',
    jumpHostId: '',
    env: 'staging' as SSHHost['env'],
    forwardAgent: false,
  });

  let mode = $state<SshMode>('direct');
  let syncedHostId: string | null = null;
  let draft = $state(freshDraft());
  let savingHost = $state(false);
  let createErr = $state('');

  $effect(() => {
    const cur = sshHostId || '';
    if (cur !== syncedHostId) {
      syncedHostId = cur;
      mode = cur ? 'saved' : mode === 'create' ? 'create' : 'direct';
    }
  });

  const selectedHost = $derived(sshHosts.find((h) => h.id === sshHostId) ?? null);
  const selectedJump = $derived(
    selectedHost?.jumpHostId
      ? (sshHosts.find((h) => h.id === selectedHost.jumpHostId)?.label ?? selectedHost.jumpHostId)
      : 'Direct',
  );
  const hostItems = $derived(sshHosts.map((h) => ({ value: h.id, label: `${h.label} (${h.username}@${h.host})` })));
  const savedItems = $derived<UiSelectItem[]>([
    { value: '', label: sshHosts.length ? 'Select a saved SSH host…' : 'No saved SSH hosts' },
    ...hostItems,
  ]);
  const jumpItems = $derived<UiSelectItem[]>([{ value: NO_JUMP, label: 'None (direct)' }, ...hostItems]);
  const parsedPort = $derived.by(() => {
    const n = /^\d+$/.test(draft.port.trim()) ? Number(draft.port.trim()) : 0;
    return Number.isInteger(n) && n >= 1 && n <= 65535 ? n : null;
  });
  const canSaveNew = $derived(!savingHost && !!draft.label.trim() && !!draft.host.trim() && parsedPort !== null);

  function envTone(env: string): 'ok' | 'warn' | 'err' {
    return env === 'production' ? 'err' : env === 'staging' ? 'warn' : 'ok';
  }
  function setMode(next: string) {
    mode = next as SshMode;
    createErr = '';
    if (mode === 'direct') {
      syncedHostId = '';
      onSelectSshHost('');
    }
  }
  function onDraftKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && (e.target as HTMLElement).tagName === 'INPUT') {
      e.preventDefault();
      void saveAndAttach();
    }
  }
  async function pickKey() {
    try {
      const picked = await coreApi.pickFile('Select SSH private key', 'SSH Keys', '*');
      if (picked) draft.keyPath = picked;
    } catch (err) {
      createErr = err instanceof Error ? err.message : String(err);
    }
  }
  async function saveAndAttach() {
    if (savingHost) return;
    createErr = '';
    if (!draft.label.trim()) return void (createErr = 'Enter a label for the SSH host.');
    if (!draft.host.trim()) return void (createErr = 'Enter an SSH hostname or IP address.');
    if (parsedPort === null) return void (createErr = 'Port must be a whole number between 1 and 65535.');
    const payload: SSHHost = {
      id: '',
      label: draft.label.trim(),
      host: draft.host.trim(),
      port: parsedPort,
      username: draft.username.trim() || 'deploy',
      authType: draft.authType,
      keyPath: draft.authType === 'key' ? draft.keyPath.trim() : '',
      secretRef: '',
      jumpHostId: draft.jumpHostId,
      env: draft.env,
      folder: '',
      forwardAgent: draft.forwardAgent,
    };
    savingHost = true;
    try {
      const saved = await sshApi.saveSSHHost(
        payload,
        draft.authType === 'agent' || draft.authType === 'fido2' ? '' : draft.secret,
      );
      draft = freshDraft();
      syncedHostId = saved.id;
      onSshHostCreated?.(saved);
      onSelectSshHost(saved.id);
      mode = 'saved';
    } catch (err) {
      createErr = err instanceof Error ? err.message : String(err);
    } finally {
      savingHost = false;
    }
  }
</script>

{#if engine === 'sqlite'}
  <div class="ssh-box row-gap-sm" role="status">
    <Icon name="info" size={14} /> Local SQLite files do not use SSH tunnels.
  </div>
{:else}
  <div class="stack ssh-root">
    <UiTabs
      items={MODE_ITEMS}
      value={mode}
      variant="segmented"
      size="sm"
      ariaLabel="SSH mode"
      onValueChange={setMode}
    />

    {#if mode === 'direct'}
      <div class="ssh-box row-gap-sm">
        <Icon name="info" size={14} /> Connect directly using the TLS mode on the General tab.
      </div>
    {:else if mode === 'saved'}
      <UiFormField label="Saved SSH host" forId="db-conn-ssh-host">
        <UiSelect
          id="db-conn-ssh-host"
          fullWidth
          ariaLabel="Saved SSH host"
          items={savedItems}
          value={sshHostId}
          onValueChange={(v) => ((syncedHostId = v), onSelectSshHost(v))}
        />
      </UiFormField>
      {#if !sshHosts.length}
        <div class="ssh-box row-between">
          <span>No saved SSH hosts yet.</span>
          <UiButton size="sm" onclick={() => setMode('create')}>Create &amp; attach</UiButton>
        </div>
      {:else if selectedHost}
        <div class="ssh-box stack">
          <div class="row-between">
            <span class="row-gap-sm min-w-0">
              <UiStatusDot tone={envTone(selectedHost.env)} />
              <strong class="truncate">{selectedHost.label}</strong>
            </span>
            <span class="badge {envTone(selectedHost.env)}">{selectedHost.env || 'local'}</span>
          </div>
          <div class="form-hint mono">{selectedHost.username}@{selectedHost.host}:{selectedHost.port || 22}</div>
          <div class="ssh-meta">
            <span>Auth: <strong>{AUTH_LABELS[selectedHost.authType] ?? selectedHost.authType}</strong></span>
            <span>Jump: <strong>{selectedJump}</strong></span>
            <span>
              Forward agent: <strong
                class={{ badge: Boolean(selectedHost.forwardAgent), warn: Boolean(selectedHost.forwardAgent) }}
              >
                {selectedHost.forwardAgent ? 'On' : 'Off'}
              </strong>
            </span>
          </div>
          {#if selectedHost.authType === 'key' && selectedHost.keyPath}
            <div class="form-hint mono truncate" title={selectedHost.keyPath}>Key: {selectedHost.keyPath}</div>
          {/if}
        </div>
      {/if}
    {:else}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="form-grid-2" onkeydown={onDraftKeydown}>
        <UiFormField label="Label" forId="db-ssh-label" required>
          <input id="db-ssh-label" class="ui-input" placeholder="Prod Bastion" bind:value={draft.label} />
        </UiFormField>
        <UiFormField label="SSH Host" forId="db-ssh-host" required>
          <input
            id="db-ssh-host"
            class="ui-input mono"
            spellcheck="false"
            placeholder="203.0.113.10"
            bind:value={draft.host}
          />
        </UiFormField>
        <UiFormField label="Port" forId="db-ssh-port" required>
          <input
            id="db-ssh-port"
            class="ui-input mono"
            inputmode="numeric"
            placeholder="22"
            aria-invalid={parsedPort === null}
            bind:value={draft.port}
          />
        </UiFormField>
        <UiFormField label="Username" forId="db-ssh-user">
          <input
            id="db-ssh-user"
            class="ui-input mono"
            spellcheck="false"
            placeholder="deploy"
            bind:value={draft.username}
          />
        </UiFormField>
        <UiFormField label="Auth type" forId="db-ssh-auth">
          <UiSelect
            id="db-ssh-auth"
            fullWidth
            ariaLabel="SSH auth type"
            items={AUTH_ITEMS}
            value={draft.authType}
            onValueChange={(v) => (draft.authType = v)}
          />
        </UiFormField>
        <UiFormField label="Environment" forId="db-ssh-env">
          <UiSelect
            id="db-ssh-env"
            fullWidth
            ariaLabel="SSH environment"
            items={ENV_ITEMS}
            value={draft.env}
            onValueChange={(v) => (draft.env = v as SSHHost['env'])}
          />
        </UiFormField>
        <UiFormField label="Jump / Bastion host" forId="db-ssh-jump" className="span-2">
          <UiSelect
            id="db-ssh-jump"
            fullWidth
            ariaLabel="Jump host"
            items={jumpItems}
            value={draft.jumpHostId || NO_JUMP}
            onValueChange={(v) => (draft.jumpHostId = v === NO_JUMP ? '' : v)}
          />
        </UiFormField>
        {#if draft.authType === 'key'}
          <UiFormField label="Private key path" forId="db-ssh-key" className="span-2">
            <div class="row-gap-sm">
              <input
                id="db-ssh-key"
                class="ui-input mono flex-1"
                spellcheck="false"
                placeholder="~/.ssh/id_ed25519"
                bind:value={draft.keyPath}
              />
              <UiButton size="sm" onclick={pickKey}>Browse</UiButton>
            </div>
          </UiFormField>
        {:else if draft.authType === 'fido2'}
          <div class="span-2 inline-banner warn" role="status">
            FIDO2 keys authenticate via your local SSH agent (no secret stored).
          </div>
        {/if}
        {#if draft.authType !== 'agent' && draft.authType !== 'fido2'}
          <UiFormField
            label={draft.authType === 'password' ? 'Password (OS Keyring)' : 'Passphrase (OS Keyring)'}
            forId="db-ssh-sec"
            className="span-2"
          >
            <input
              id="db-ssh-sec"
              class="ui-input"
              type="password"
              autocomplete="new-password"
              placeholder="Stored in OS Keyring"
              bind:value={draft.secret}
            />
          </UiFormField>
        {/if}
        <div class="span-2 stack">
          <label class="ssh-chk" for="db-ssh-fwd">
            <input id="db-ssh-fwd" type="checkbox" bind:checked={draft.forwardAgent} />
            <span>Forward local SSH agent</span>
          </label>
          {#if draft.forwardAgent}
            <span class="form-hint">Exposes your local SSH agent socket to privileged users on this host.</span>
          {/if}
        </div>
      </div>
      {#if createErr}<div class="field-error" role="alert">{createErr}</div>{/if}
      <div class="form-actions">
        <UiButton variant="primary" size="sm" loading={savingHost} disabled={!canSaveNew} onclick={saveAndAttach}>
          {savingHost ? 'Saving…' : 'Save & attach SSH host'}
        </UiButton>
      </div>
    {/if}
  </div>
{/if}

<style>
  .ssh-root {
    gap: 12px;
  }
  .ssh-root :global(.span-2) {
    grid-column: 1 / -1;
  }
  .ssh-box {
    padding: 10px 12px;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .ssh-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .ssh-meta strong {
    color: var(--text-2);
    font-weight: 500;
  }
  .ssh-chk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
    width: fit-content;
  }
  .ssh-chk input {
    width: auto;
    margin: 0;
  }
</style>
