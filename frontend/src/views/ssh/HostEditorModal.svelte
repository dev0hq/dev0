<script lang="ts">
  import { untrack } from 'svelte';
  import { UiDialog } from '../../components/ui';
  import type { SSHHost } from '../../lib/types';

  interface Props {
    open: boolean;
    editingExisting: boolean;
    hostForm: SSHHost;
    hostSecret: string;
    hosts: SSHHost[];
    saving?: boolean;
    activeTabCount?: number;
    activeTunnelCount?: number;
    onClose: () => void;
    onSave: () => void | Promise<void>;
    onDelete: (host: SSHHost) => void;
    onPickKey: () => void;
    onFormChange: (next: SSHHost) => void;
    onSecretChange: (val: string) => void;
  }

  let {
    open,
    editingExisting,
    hostForm,
    hostSecret,
    hosts,
    saving = false,
    activeTabCount = 0,
    activeTunnelCount = 0,
    onClose,
    onSave,
    onDelete,
    onPickKey,
    onFormChange,
    onSecretChange,
  }: Props = $props();

  let wasOpen = false;
  let frozenTitle = $state('');
  let portDraft = $state('22');

  $effect(() => {
    const isOpen = open;
    untrack(() => {
      if (isOpen && !wasOpen) {
        frozenTitle = editingExisting ? `Edit ${hostForm.label}` : 'New SSH host';
        portDraft = String(hostForm.port ?? 22);
      }
      wasOpen = isOpen;
    });
  });

  function patch(fields: Partial<SSHHost>) {
    onFormChange({ ...hostForm, ...fields });
  }

  const parsedPort = $derived.by(() => {
    const trimmed = portDraft.trim();
    if (!/^\d+$/.test(trimmed)) return null;
    const n = Number(trimmed);
    if (!Number.isInteger(n) || n < 1 || n > 65535) return null;
    return n;
  });

  const validationError = $derived.by(() => {
    if (!hostForm.label.trim()) return 'Enter a label for this host.';
    if (!hostForm.host.trim()) return 'Enter a hostname or IP address.';
    if (parsedPort === null) return 'Port must be a whole number between 1 and 65535.';
    return '';
  });

  const secretLabel = $derived(
    hostForm.authType === 'password'
      ? 'SSH password (Windows Credential Manager)'
      : hostForm.authType === 'agent'
        ? 'SSH agent uses your loaded OS keys (no secret stored)'
        : 'Key passphrase (optional, Windows Credential Manager)',
  );

  const secretPlaceholder = $derived(
    hostForm.authType === 'password'
      ? editingExisting
        ? 'Leave blank to keep saved password'
        : 'Enter SSH password'
      : editingExisting
        ? 'Leave blank to keep saved passphrase'
        : 'Leave blank if key has no passphrase',
  );

  function handlePortInput(val: string) {
    portDraft = val;
    const trimmed = val.trim();
    if (/^\d+$/.test(trimmed)) {
      const n = Number(trimmed);
      if (Number.isInteger(n) && n >= 1 && n <= 65535) {
        patch({ port: n });
      }
    }
  }

  function handleSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (saving || validationError || parsedPort === null) return;
    if (hostForm.port !== parsedPort) {
      patch({ port: parsedPort });
    }
    void onSave();
  }
</script>

<UiDialog
  {open}
  {onClose}
  ariaLabel={editingExisting ? 'Edit SSH host' : 'New SSH host'}
  level="modal"
  width="560px"
  padding="18px"
  initialFocus="#ssh-host-label"
  dismissible={!saving}
>
  <div class="host-modal">
    <h2>{frozenTitle || (editingExisting ? `Edit ${hostForm.label}` : 'New SSH host')}</h2>

    {#if editingExisting && (activeTabCount > 0 || activeTunnelCount > 0)}
      <div class="warn-banner" role="alert">
        Saving changes disconnects {activeTabCount} active tab{activeTabCount === 1 ? '' : 's'}{activeTunnelCount > 0
          ? ` and ${activeTunnelCount} tunnel${activeTunnelCount === 1 ? '' : 's'}`
          : ''} for this host.
      </div>
    {/if}

    <form class="form-body" onsubmit={handleSubmit}>
      <div class="form-grid">
        <label class="field">
          <span>Label</span>
          <input
            id="ssh-host-label"
            placeholder="Prod Web 1"
            value={hostForm.label}
            oninput={(e) => patch({ label: (e.currentTarget as HTMLInputElement).value })}
          />
        </label>
        <label class="field">
          <span>Folder / Group</span>
          <input
            placeholder="Production, Clients…"
            value={hostForm.folder}
            oninput={(e) => patch({ folder: (e.currentTarget as HTMLInputElement).value })}
          />
        </label>
        <label class="field">
          <span>Hostname / IP</span>
          <input
            class="mono"
            spellcheck="false"
            placeholder="203.0.113.10"
            value={hostForm.host}
            oninput={(e) => patch({ host: (e.currentTarget as HTMLInputElement).value })}
          />
        </label>
        <label class="field">
          <span>Port (1–65535)</span>
          <input
            class="mono"
            type="text"
            inputmode="numeric"
            placeholder="22"
            value={portDraft}
            aria-invalid={parsedPort === null}
            oninput={(e) => handlePortInput((e.currentTarget as HTMLInputElement).value)}
          />
        </label>
        <label class="field">
          <span>Username</span>
          <input
            class="mono"
            spellcheck="false"
            placeholder="deploy"
            value={hostForm.username}
            oninput={(e) => patch({ username: (e.currentTarget as HTMLInputElement).value })}
          />
        </label>
        <label class="field">
          <span>Environment</span>
          <select
            value={hostForm.env}
            onchange={(e) => patch({ env: (e.currentTarget as HTMLSelectElement).value as SSHHost['env'] })}
          >
            <option value="local">local</option>
            <option value="staging">staging</option>
            <option value="production">production</option>
          </select>
        </label>
        <label class="field">
          <span>Auth method</span>
          <select
            value={hostForm.authType}
            onchange={(e) => patch({ authType: (e.currentTarget as HTMLSelectElement).value as SSHHost['authType'] })}
          >
            <option value="key">SSH private key</option>
            <option value="agent">SSH Agent (OpenSSH / Pageant)</option>
            <option value="password">Password</option>
          </select>
        </label>
        <label class="field">
          <span>Jump / Bastion host</span>
          <select
            value={hostForm.jumpHostId}
            onchange={(e) => patch({ jumpHostId: (e.currentTarget as HTMLSelectElement).value })}
          >
            <option value="">None (direct)</option>
            {#each hosts.filter((h) => h.id !== hostForm.id) as j (j.id)}
              <option value={j.id}>{j.label} ({j.username}@{j.host})</option>
            {/each}
          </select>
        </label>
        {#if hostForm.authType === 'key'}
          <label class="field span-all">
            <span>SSH key path (optional)</span>
            <div class="inline">
              <input
                class="mono"
                spellcheck="false"
                style="flex:1;min-width:0;"
                placeholder="C:\Users\you\.ssh\id_ed25519"
                value={hostForm.keyPath}
                oninput={(e) => patch({ keyPath: (e.currentTarget as HTMLInputElement).value })}
              />
              <button class="btn btn-sm" type="button" onclick={onPickKey}>Browse</button>
            </div>
          </label>
        {/if}
        {#if hostForm.authType !== 'agent'}
          <label class="field span-all">
            <span>{secretLabel}</span>
            <input
              type="password"
              autocomplete="new-password"
              placeholder={secretPlaceholder}
              value={hostSecret}
              oninput={(e) => onSecretChange((e.currentTarget as HTMLInputElement).value)}
            />
          </label>
        {/if}
      </div>

      {#if validationError}
        <div class="val-msg" role="status">{validationError}</div>
      {/if}

      <div class="modal-foot">
        {#if editingExisting}
          <button class="btn btn-danger" type="button" disabled={saving} onclick={() => onDelete(hostForm)}>
            Delete
          </button>
        {/if}
        <div class="actions" style="margin-left:auto;">
          <button class="btn" type="button" disabled={saving} onclick={onClose}>Cancel</button>
          <button class="btn btn-primary" type="submit" disabled={saving || Boolean(validationError)}>
            {saving ? 'Saving…' : editingExisting ? 'Save changes' : 'Create host'}
          </button>
        </div>
      </div>
    </form>
  </div>
</UiDialog>

<style>
  .host-modal {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .host-modal h2 {
    margin: 0;
    font-size: 1.1429rem;
  }
  .warn-banner {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--accent-border);
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
    font-size: 0.8571rem;
  }
  .form-body {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .form-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--control-gap);
  }
  .span-all {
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
  .field input,
  .field select {
    height: 32px;
    padding: 0 8px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
    min-width: 0;
  }
  .val-msg {
    font-size: 0.8571rem;
    color: var(--red);
  }
  .modal-foot {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .inline {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  @media (max-width: 980px) {
    .form-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
