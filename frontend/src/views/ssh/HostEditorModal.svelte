<script lang="ts">
  import { untrack } from 'svelte';
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { SSHHost } from '../../lib/types';

  interface Props {
    open: boolean;
    editingExisting: boolean;
    hostForm: SSHHost;
    hostSecret: string;
    hosts: SSHHost[];
    saving?: boolean;
    saveError?: string;
    activeTabCount?: number;
    activeTunnelCount?: number;
    onClose: () => void;
    onSave: () => void | Promise<void>;
    onDelete: (host: SSHHost) => void;
    onPickKey: () => void;
    onFormChange: (next: SSHHost) => void;
    onSecretChange: (val: string) => void;
  }

  const NO_JUMP = '__none__';

  const envItems: UiSelectItem[] = [
    { value: 'local', label: 'local' },
    { value: 'staging', label: 'staging' },
    { value: 'production', label: 'production' },
  ];

  const authItems: UiSelectItem[] = [
    { value: 'key', label: 'SSH private key' },
    { value: 'agent', label: 'SSH Agent' },
    { value: 'fido2', label: 'FIDO2 Security Key (sk-*)' },
    { value: 'password', label: 'Password' },
  ];

  let {
    open,
    editingExisting,
    hostForm,
    hostSecret,
    hosts,
    saving = false,
    saveError = '',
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

  const jumpHostItems = $derived<UiSelectItem[]>([
    { value: NO_JUMP, label: 'None (direct)' },
    ...hosts
      .filter((h) => h.id !== hostForm.id)
      .map((j) => ({ value: j.id, label: `${j.label} (${j.username}@${j.host})` })),
  ]);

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
      ? 'SSH password (OS Keyring)'
      : hostForm.authType === 'fido2'
        ? 'FIDO2 sk-* hardware keys authenticate via your local SSH agent (touch required)'
        : hostForm.authType === 'agent'
          ? 'SSH agent uses your loaded OS keys (no secret stored)'
          : 'Key passphrase (optional, OS Keyring)',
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
  title={frozenTitle || (editingExisting ? `Edit ${hostForm.label}` : 'New SSH host')}
  level="modal"
  width="560px"
  initialFocus="#ssh-host-label"
  dismissible={!saving}
>
  <div class="stack host-editor-modal">
    {#if editingExisting && (activeTabCount > 0 || activeTunnelCount > 0)}
      <div class="inline-banner warn warn-box" role="alert">
        Saving changes disconnects {activeTabCount} active tab{activeTabCount === 1 ? '' : 's'}{activeTunnelCount > 0
          ? ` and ${activeTunnelCount} tunnel${activeTunnelCount === 1 ? '' : 's'}`
          : ''} for this host.
      </div>
    {/if}

    <form class="stack host-editor-form" onsubmit={handleSubmit}>
      <div class="form-grid-2">
        <UiFormField label="Label" forId="ssh-host-label">
          <input
            id="ssh-host-label"
            class="ui-input w-full"
            placeholder="Prod Web 1"
            value={hostForm.label}
            oninput={(e) => patch({ label: (e.currentTarget as HTMLInputElement).value })}
          />
        </UiFormField>
        <UiFormField label="Folder / Group" forId="ssh-host-folder">
          <input
            id="ssh-host-folder"
            class="ui-input w-full"
            placeholder="Production, Clients…"
            value={hostForm.folder}
            oninput={(e) => patch({ folder: (e.currentTarget as HTMLInputElement).value })}
          />
        </UiFormField>
        <UiFormField label="Hostname / IP" forId="ssh-host-addr">
          <input
            id="ssh-host-addr"
            class="ui-input mono w-full"
            spellcheck="false"
            placeholder="203.0.113.10"
            value={hostForm.host}
            oninput={(e) => patch({ host: (e.currentTarget as HTMLInputElement).value })}
          />
        </UiFormField>
        <UiFormField label="Port (1–65535)" forId="ssh-host-port">
          <input
            id="ssh-host-port"
            class="ui-input mono w-full"
            type="text"
            inputmode="numeric"
            placeholder="22"
            value={portDraft}
            aria-invalid={parsedPort === null}
            oninput={(e) => handlePortInput((e.currentTarget as HTMLInputElement).value)}
          />
        </UiFormField>
        <UiFormField label="Username" forId="ssh-host-user">
          <input
            id="ssh-host-user"
            class="ui-input mono w-full"
            spellcheck="false"
            placeholder="deploy"
            value={hostForm.username}
            oninput={(e) => patch({ username: (e.currentTarget as HTMLInputElement).value })}
          />
        </UiFormField>
        <UiFormField label="Environment" forId="ssh-host-env">
          <UiSelect
            id="ssh-host-env"
            fullWidth
            ariaLabel="Environment"
            items={envItems}
            value={hostForm.env}
            onValueChange={(next) => patch({ env: next as SSHHost['env'] })}
          />
        </UiFormField>
        <UiFormField label="Auth method" forId="ssh-host-auth">
          <UiSelect
            id="ssh-host-auth"
            fullWidth
            ariaLabel="Auth method"
            items={authItems}
            value={hostForm.authType}
            onValueChange={(next) => patch({ authType: next as SSHHost['authType'] })}
          />
        </UiFormField>
        <UiFormField label="Jump / Bastion host" forId="ssh-host-jump">
          <UiSelect
            id="ssh-host-jump"
            fullWidth
            ariaLabel="Jump or bastion host"
            items={jumpHostItems}
            value={hostForm.jumpHostId || NO_JUMP}
            onValueChange={(next) => patch({ jumpHostId: next === NO_JUMP ? '' : next })}
          />
        </UiFormField>
        {#if hostForm.authType === 'key'}
          <UiFormField label="SSH key path (optional)" forId="ssh-host-key" className="span-all">
            <div class="row-gap-sm">
              <input
                id="ssh-host-key"
                class="ui-input mono flex-1"
                spellcheck="false"
                placeholder="~/.ssh/id_ed25519"
                value={hostForm.keyPath}
                oninput={(e) => patch({ keyPath: (e.currentTarget as HTMLInputElement).value })}
              />
              <UiButton size="sm" onclick={onPickKey}>Browse</UiButton>
            </div>
          </UiFormField>
        {/if}
        {#if hostForm.authType === 'fido2'}
          <div class="span-all inline-banner warn warn-box" role="status">
            Supports <code>sk-ssh-ed25519@openssh.com</code> and <code>sk-ecdsa-sha2-nistp256@openssh.com</code>
            hardware tokens loaded in your local SSH agent (<code>ssh-add</code>).
          </div>
        {/if}
        {#if hostForm.authType !== 'agent' && hostForm.authType !== 'fido2'}
          <UiFormField label={secretLabel} forId="ssh-host-secret" className="span-all">
            <input
              id="ssh-host-secret"
              class="ui-input w-full"
              type="password"
              autocomplete="new-password"
              placeholder={secretPlaceholder}
              value={hostSecret}
              oninput={(e) => onSecretChange((e.currentTarget as HTMLInputElement).value)}
            />
          </UiFormField>
        {/if}
        <div class="span-all fwd-agent-box">
          <label class="fwd-agent-toggle" for="ssh-host-forward-agent">
            <input
              id="ssh-host-forward-agent"
              type="checkbox"
              checked={Boolean(hostForm.forwardAgent)}
              onchange={(e) => patch({ forwardAgent: (e.currentTarget as HTMLInputElement).checked })}
            />
            <span>Forward local SSH agent to this host</span>
            {#if hostForm.forwardAgent}
              <span class="badge warn">Agent fwd</span>
            {/if}
          </label>
          <p class="fwd-agent-note">
            Off by default. Lets commands on this host authenticate using keys loaded in your local SSH agent.
          </p>
          {#if hostForm.forwardAgent && isProdEnv(hostForm.env)}
            <div class="inline-banner warn warn-box" role="alert">
              Production warning: root users on this production host can access your forwarded SSH agent while
              connected. Enable only if you trust this server.
            </div>
          {:else if hostForm.forwardAgent}
            <div class="inline-banner warn warn-box" role="status">
              Agent forwarding exposes your local SSH agent socket to privileged users on this remote host for the
              duration of the connection.
            </div>
          {/if}
        </div>
      </div>

      {#if validationError}
        <div class="field-error" role="status">{validationError}</div>
      {:else if saveError}
        <div class="field-error" role="alert">{saveError}</div>
      {/if}

      <div class="modal-foot">
        {#if editingExisting}
          <UiButton variant="ghost" className="delete-host-btn" disabled={saving} onclick={() => onDelete(hostForm)}>
            Delete
          </UiButton>
        {/if}
        <div class="row-gap foot-right">
          <UiButton disabled={saving} onclick={onClose}>Cancel</UiButton>
          <UiButton variant="primary" type="submit" loading={saving} disabled={saving || Boolean(validationError)}>
            {saving ? 'Saving…' : editingExisting ? 'Save changes' : 'Create host'}
          </UiButton>
        </div>
      </div>
    </form>
  </div>
</UiDialog>

<style>
  .warn-box {
    border: 1px solid var(--accent-border);
    border-radius: var(--radius-md);
  }
  .host-editor-form :global(.span-all) {
    grid-column: 1 / -1;
  }
  .modal-foot {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
  }
  .foot-right {
    margin-left: auto;
  }
  .host-editor-modal :global(.delete-host-btn) {
    color: var(--red);
  }
  .fwd-agent-box {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding-top: 6px;
    border-top: 1px solid var(--border);
  }
  .fwd-agent-toggle {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    cursor: pointer;
  }
  .fwd-agent-note {
    margin: 0;
    font-size: 0.7857rem;
    color: var(--muted);
  }
</style>
