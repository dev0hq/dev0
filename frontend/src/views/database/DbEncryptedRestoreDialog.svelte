<script lang="ts">
  import { UiAlertDialog, UiButton, UiDialog, UiFormField } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DBConnection } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';

  interface Props {
    open: boolean;
    initialPath?: string;
    active: DBConnection | null;
    onClose: () => void;
    onRestored?: (connId: string) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { open, initialPath = '', active, onClose, onRestored, onLog }: Props = $props();

  let encPath = $state('');
  let encPassphrase = $state('');
  let encErr = $state('');
  let encRestoring = $state(false);
  let encProdConfirmOpen = $state(false);
  let prevOpen = false;

  $effect(() => {
    if (open && !prevOpen) {
      encPath = initialPath;
      encPassphrase = '';
      encErr = '';
      encProdConfirmOpen = false;
    } else if (!open && prevOpen) {
      encPassphrase = '';
      encProdConfirmOpen = false;
    }
    prevOpen = open;
  });

  function closeDialog() {
    if (encRestoring) return;
    encPassphrase = '';
    encProdConfirmOpen = false;
    encErr = '';
    onClose();
  }

  async function pickEncryptedFile() {
    try {
      const picked = await coreApi.pickFile('Select encrypted backup', 'Encrypted SQL Backup', '*.enc');
      if (picked) encPath = picked;
    } catch (err) {
      encErr = String(err);
    }
  }

  function submitRestore() {
    if (!active || active.readOnly || encRestoring) return;
    if (!encPath.trim()) return void (encErr = 'Select an encrypted .sql.gz.enc backup file.');
    if (!encPassphrase.trim()) return void (encErr = 'Enter the decryption passphrase.');
    encErr = '';
    if (isProdEnv(active.env)) {
      encProdConfirmOpen = true;
      return;
    }
    void runRestore(false);
  }

  async function runRestore(confirmProd: boolean) {
    encProdConfirmOpen = false;
    if (!active) return;
    const connId = active.id;
    const targetPath = encPath.trim();
    const secret = encPassphrase;
    encPassphrase = '';
    encRestoring = true;
    encErr = '';
    try {
      const res = await databaseApi.restoreEncryptedDBBackup(connId, targetPath, secret, confirmProd);
      onLog?.('backup', 'ok', `Restored ${res.statements} statements from encrypted backup (${res.durationMs} ms)`);
      onClose();
      onRestored?.(connId);
    } catch (err) {
      encErr = String(err);
      onLog?.('backup', 'err', encErr);
    } finally {
      encPassphrase = '';
      encRestoring = false;
    }
  }
</script>

<UiDialog
  {open}
  onClose={closeDialog}
  title="Restore encrypted backup"
  description={active ? `Decrypt and restore into "${active.label}" [${active.env}]` : 'Decrypt .sql.gz.enc backup'}
  width="500px"
  dismissible={!encRestoring}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      submitRestore();
    }}
  >
    <UiFormField label="Encrypted backup file (.sql.gz.enc)" forId="enc-restore-path" required>
      <div class="row-gap-sm">
        <input
          id="enc-restore-path"
          class="ui-input mono flex-1"
          type="text"
          disabled={encRestoring}
          placeholder="Select backup.sql.gz.enc…"
          bind:value={encPath}
        />
        <UiButton size="sm" disabled={encRestoring} onclick={pickEncryptedFile}>Browse…</UiButton>
      </div>
    </UiFormField>
    <UiFormField
      label="Decryption passphrase"
      forId="enc-restore-pass"
      required
      hint="Cleared immediately after submission."
    >
      <input
        id="enc-restore-pass"
        class="ui-input"
        type="password"
        autocomplete="new-password"
        disabled={encRestoring}
        placeholder="Enter passphrase…"
        bind:value={encPassphrase}
      />
    </UiFormField>
    {#if encErr}<div class="field-error" role="alert">{encErr}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={encRestoring} onclick={closeDialog}>Cancel</UiButton>
      <UiButton
        variant={isProdEnv(active?.env) ? 'danger' : 'primary'}
        type="submit"
        disabled={encRestoring || !active || active.readOnly}
        loading={encRestoring}
      >
        {encRestoring ? 'Restoring…' : 'Restore backup'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<UiAlertDialog
  open={encProdConfirmOpen}
  title="Restore encrypted backup to production?"
  description={`Decrypt and execute "${encPath.split(/[/\\]/).pop() ?? encPath}" against production connection "${active?.label ?? ''}"? This may modify or overwrite production data.`}
  onClose={() => (encProdConfirmOpen = false)}
>
  {#snippet actions()}
    <UiButton onclick={() => (encProdConfirmOpen = false)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void runRestore(true)}>Restore to production</UiButton>
  {/snippet}
</UiAlertDialog>
