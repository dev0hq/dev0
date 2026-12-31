<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiTabs } from '../../components/ui';
  import { workspacesApi, type WorkspaceVaultResult, type WorkspaceVaultStatus } from './api';

  export type VaultModalAction = 'seal' | 'unseal' | 'rotate' | 'lock' | 'delete-key';

  interface Props {
    open: boolean;
    projectDir: string;
    vaultStatus: WorkspaceVaultStatus | null;
    onClose: () => void;
    onCompleted: (action: 'seal' | 'unseal' | 'rotate' | 'lock' | 'delete-key', res: WorkspaceVaultResult) => void;
  }

  let { open, projectDir, vaultStatus, onClose, onCompleted }: Props = $props();

  let tab = $state<'unseal' | 'seal' | 'rotate' | 'diff'>('unseal');
  let passphrase = $state('');
  let rows = $state<{ key: string; value: string }[]>([{ key: '', value: '' }]);
  let busy = $state(false);
  let errMsg = $state('');

  const modeTabs = [
    { id: 'unseal', label: 'Unseal' },
    { id: 'seal', label: 'Seal' },
    { id: 'rotate', label: 'Rotate' },
    { id: 'diff', label: 'Diff' },
  ];

  $effect(() => {
    if (open) {
      tab = vaultStatus?.vaultExists ? 'unseal' : 'seal';
      passphrase = '';
      rows = [{ key: '', value: '' }];
      errMsg = '';
    }
  });

  async function handleLock() {
    busy = true;
    errMsg = '';
    try {
      await workspacesApi.lockWorkspaceVault(projectDir);
      onCompleted('lock', { path: projectDir, vaultPath: '', secretCount: 0, keys: [], storedInRing: false });
      clearSecretsAndClose();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function handleDeleteKey(key: string) {
    busy = true;
    errMsg = '';
    try {
      const next = await workspacesApi.deleteWorkspaceVaultKey(projectDir, key);
      onCompleted('delete-key', {
        path: projectDir,
        vaultPath: '',
        secretCount: next.unsealedKeys.length,
        keys: next.unsealedKeys,
        storedInRing: next.unsealedKeys.length > 0,
      });
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  function clearSecretsAndClose() {
    passphrase = '';
    rows = [{ key: '', value: '' }];
    errMsg = '';
    onClose();
  }

  function addRow() {
    rows = [...rows, { key: '', value: '' }];
  }

  function removeRow(idx: number) {
    rows = rows.length > 1 ? rows.filter((_, i) => i !== idx) : [{ key: '', value: '' }];
  }

  async function handleUnseal() {
    if (passphrase.length < 12) {
      errMsg = 'Passphrase must be at least 12 characters.';
      return;
    }
    busy = true;
    errMsg = '';
    try {
      const res = await workspacesApi.unsealWorkspaceVault(projectDir, passphrase);
      passphrase = '';
      onCompleted('unseal', res);
      clearSecretsAndClose();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function handleSeal() {
    if (passphrase.length < 12) {
      errMsg = 'Passphrase must be at least 12 characters.';
      return;
    }
    const secrets: Record<string, string> = {};
    for (const row of rows) {
      const k = row.key.trim();
      if (!k) continue;
      secrets[k] = row.value;
    }
    if (Object.keys(secrets).length === 0) {
      errMsg = 'Add at least one secret key and value.';
      return;
    }
    busy = true;
    errMsg = '';
    try {
      const res = await workspacesApi.sealWorkspaceVault(projectDir, passphrase, secrets);
      onCompleted('seal', res);
      clearSecretsAndClose();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog
  {open}
  title="Workspace Vault (.dev0.vault)"
  description="Encrypted with scrypt + AES-256-GCM. Unsealed secrets stay strictly in your OS Keyring, never config.json or SQLite."
  width="540px"
  onClose={clearSecretsAndClose}
>
  <div class="vault-body">
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Vault action"
      items={modeTabs}
      value={tab}
      onValueChange={(next) => {
        tab = next as 'unseal' | 'seal' | 'rotate' | 'diff';
        errMsg = '';
      }}
    />

    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}

    {#if vaultStatus?.unsealedKeys?.length}
      <div class="vault-ring-info mono">
        <div class="row-between">
          <span>OS Keyring keys ({vaultStatus.unsealedKeys.length})</span>
          <UiButton size="sm" variant="ghost" icon="lock" disabled={busy} onclick={() => void handleLock()}>
            Lock
          </UiButton>
        </div>
        <div class="vault-key-chips">
          {#each vaultStatus.unsealedKeys as keyName (keyName)}
            <span class="vault-key-chip">
              <span>{keyName}</span>
              <UiButton
                size="sm"
                variant="icon"
                icon="trash"
                ariaLabel="Delete key {keyName} from OS Keyring"
                disabled={busy}
                onclick={() => void handleDeleteKey(keyName)}
              />
            </span>
          {/each}
        </div>
      </div>
    {/if}

    {#if tab === 'rotate' || tab === 'diff'}
      {#await import('./WorkspacesVaultManageTabs.svelte') then mod}
        <mod.default
          mode={tab}
          {projectDir}
          vaultExists={Boolean(vaultStatus?.vaultExists)}
          onError={(msg) => (errMsg = msg)}
          onRotated={(res) => {
            onCompleted('rotate', res);
            clearSecretsAndClose();
          }}
          onApplied={(res) => {
            onCompleted('unseal', res);
            clearSecretsAndClose();
          }}
        />
      {/await}
    {:else}
      <UiFormField label="Vault passphrase (min 12 chars)" forId="ws-vault-pass">
        <input
          id="ws-vault-pass"
          class="ui-input"
          type="password"
          autocomplete="off"
          placeholder="Enter team vault passphrase…"
          bind:value={passphrase}
        />
      </UiFormField>
    {/if}

    {#if tab === 'seal'}
      <div class="vault-rows">
        <div class="vault-rows-head">
          <span class="muted">Secrets to encrypt into .dev0.vault</span>
          <UiButton size="sm" variant="ghost" icon="plus" onclick={addRow}>Add key</UiButton>
        </div>
        {#each rows as row, idx (idx)}
          <div class="vault-row">
            <input
              class="ui-input mono"
              type="text"
              aria-label="Secret key {idx + 1}"
              placeholder="APP_KEY"
              bind:value={row.key}
            />
            <input
              class="ui-input mono"
              type="password"
              autocomplete="off"
              aria-label="Secret value {idx + 1}"
              placeholder="secret value"
              bind:value={row.value}
            />
            <UiButton
              size="sm"
              variant="icon"
              icon="trash"
              ariaLabel="Remove secret row {idx + 1}"
              onclick={() => removeRow(idx)}
            />
          </div>
        {/each}
      </div>
    {:else if tab === 'unseal' && !vaultStatus?.vaultExists}
      <p class="muted vault-hint">No .dev0.vault file exists in this workspace yet. Switch to Seal to create one.</p>
    {/if}

    <div class="vault-actions">
      <UiButton onclick={clearSecretsAndClose}>Cancel</UiButton>
      {#if tab === 'unseal'}
        <UiButton
          variant="primary"
          icon="unlock"
          loading={busy}
          disabled={busy || !vaultStatus?.vaultExists || passphrase.length < 12}
          onclick={() => void handleUnseal()}
        >
          Unseal into Keyring
        </UiButton>
      {:else if tab === 'seal'}
        <UiButton
          variant="primary"
          icon="lock"
          loading={busy}
          disabled={busy || passphrase.length < 12}
          onclick={() => void handleSeal()}
        >
          Seal .dev0.vault
        </UiButton>
      {/if}
    </div>
  </div>
</UiDialog>

<style>
  .vault-body {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .vault-ring-info {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 0.7857rem;
    padding: 6px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .vault-key-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .vault-key-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 4px 1px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--surface);
  }
  .vault-rows {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .vault-rows-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 0.8571rem;
  }
  .vault-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.3fr) auto;
    gap: 6px;
    align-items: center;
  }
  .vault-hint {
    margin: 0;
    font-size: 0.8571rem;
  }
  .vault-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding-top: 4px;
  }
</style>
