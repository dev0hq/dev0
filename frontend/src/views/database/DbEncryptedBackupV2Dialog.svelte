<script lang="ts">
  import { UiAlertDialog, UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { DBConnection } from '../../lib/types';
  import {
    databaseApi,
    isProdEnv,
    type BackupKeyringRef,
    type DBBackupSchedule,
    type EncryptedBackupHeaderInfo,
  } from '../../modules/database/api';
  import { formatBytes } from './dbHelpers';

  interface Props {
    open: boolean;
    mode: 'export' | 'restore';
    initialPath?: string;
    active: DBConnection | null;
    onClose: () => void;
    onDone?: (connId: string) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { open, mode, initialPath = '', active, onClose, onDone, onLog }: Props = $props();

  let schedules = $state.raw<DBBackupSchedule[]>([]);
  let standaloneRefs = $state.raw<BackupKeyringRef[]>([]);
  let loadingRefs = $state(false);
  let selectedRef = $state('');
  let addingRef = $state(false);
  let newRefLabel = $state('');
  let newRefPass = $state('');
  let savingRef = $state(false);
  let filePath = $state('');
  let includeDrop = $state(true);
  let headerInfo = $state.raw<EncryptedBackupHeaderInfo | null>(null);
  let busy = $state(false);
  let errMsg = $state('');
  let prodConfirmOpen = $state(false);
  let prevOpen = false;

  const refItems = $derived<UiSelectItem[]>([
    ...standaloneRefs.map((r) => ({
      value: r.passphraseRef,
      label: `${r.label} (keyring · ${r.passphraseRef.slice(0, 12)}…)`,
    })),
    ...schedules.map((s) => ({
      value: s.passphraseRef,
      label: `${s.label} (schedule · ${s.passphraseRef.slice(0, 12)}…)`,
    })),
  ]);
  const selectedStandalone = $derived(standaloneRefs.find((r) => r.passphraseRef === selectedRef) ?? null);
  const activeIsProd = $derived(isProdEnv(active?.env));

  $effect(() => {
    if (open && !prevOpen) {
      filePath = initialPath;
      errMsg = '';
      headerInfo = null;
      prodConfirmOpen = false;
      addingRef = false;
      newRefLabel = '';
      newRefPass = '';
      void loadRefs();
      if (mode === 'restore' && initialPath) void inspectFile(initialPath);
    }
    prevOpen = open;
  });

  async function loadRefs() {
    loadingRefs = true;
    try {
      const [refs, scheds] = await Promise.all([
        databaseApi.listDBBackupKeyringRefs().catch(() => [] as BackupKeyringRef[]),
        active ? databaseApi.listDBBackupSchedules(active.id) : Promise.resolve([] as DBBackupSchedule[]),
      ]);
      standaloneRefs = refs;
      schedules = scheds.filter((s) => Boolean(s.passphraseRef));
      const all = [...refs.map((r) => r.passphraseRef), ...schedules.map((s) => s.passphraseRef)];
      if (!selectedRef || !all.includes(selectedRef)) selectedRef = all[0] ?? '';
    } catch (err) {
      errMsg = String(err);
    } finally {
      loadingRefs = false;
    }
  }

  async function saveNewRef() {
    if (!newRefLabel.trim() || !newRefPass.trim() || savingRef) {
      errMsg = 'Enter both a label and a passphrase to save a keyring reference.';
      return;
    }
    savingRef = true;
    errMsg = '';
    const secret = newRefPass;
    newRefPass = '';
    try {
      const saved = await databaseApi.saveDBBackupKeyringRef(newRefLabel.trim(), secret);
      standaloneRefs = [...standaloneRefs, saved];
      selectedRef = saved.passphraseRef;
      newRefLabel = '';
      addingRef = false;
      onLog?.('backup', 'ok', `Saved OS keyring reference "${saved.label}"`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      savingRef = false;
    }
  }

  async function deleteSelectedStandaloneRef() {
    if (!selectedStandalone || busy) return;
    try {
      await databaseApi.deleteDBBackupKeyringRef(selectedStandalone.id);
      standaloneRefs = standaloneRefs.filter((r) => r.id !== selectedStandalone.id);
      selectedRef = standaloneRefs[0]?.passphraseRef ?? schedules[0]?.passphraseRef ?? '';
      onLog?.('backup', 'ok', `Removed OS keyring reference "${selectedStandalone.label}"`);
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function inspectFile(path: string) {
    if (!path.trim()) {
      headerInfo = null;
      return;
    }
    try {
      headerInfo = await databaseApi.inspectEncryptedDBBackup(path.trim());
    } catch {
      headerInfo = null;
    }
  }

  async function pickPath() {
    try {
      if (mode === 'export') {
        const defaultName = `${active?.label?.toLowerCase().replace(/[^a-z0-9]+/g, '-') || 'backup'}.sql.gz.enc`;
        const dir = await coreApi.pickDirectory('Choose backup output folder');
        if (dir) {
          const sep = dir.includes('\\') ? '\\' : '/';
          filePath = `${dir.replace(/[/\\]+$/, '')}${sep}${defaultName}`;
        }
      } else {
        const picked = await coreApi.pickFile('Select encrypted backup', 'Encrypted SQL Backup', '*.enc');
        if (picked) {
          filePath = picked;
          await inspectFile(picked);
        }
      }
    } catch (err) {
      errMsg = String(err);
    }
  }

  function submit() {
    if (!active || busy) return;
    if (!selectedRef) {
      errMsg = 'Select or create an OS keyring passphrase reference first.';
      return;
    }
    if (!filePath.trim()) {
      errMsg = mode === 'export' ? 'Choose an output file path.' : 'Select an encrypted .sql.gz.enc file.';
      return;
    }
    errMsg = '';
    if (mode === 'restore' && activeIsProd) {
      prodConfirmOpen = true;
      return;
    }
    void execute(false);
  }

  async function execute(confirmProd: boolean) {
    prodConfirmOpen = false;
    if (!active || !selectedRef) return;
    busy = true;
    errMsg = '';
    const targetPath = filePath.trim();
    try {
      if (mode === 'export') {
        const res = await databaseApi.exportEncryptedDBBackupV2(
          active.id,
          {
            outPath: targetPath,
            includeCreateDb: false,
            includeDropTable: includeDrop,
            includeCreateTable: true,
            includeTruncate: false,
            includeData: true,
            insertBatchSize: 100,
            gzip: true,
          },
          selectedRef,
        );
        onLog?.(
          'backup',
          'ok',
          `Exported DEV0ENC2 backup ${targetPath.split(/[/\\]/).pop()} (${res.rows} rows, ${formatBytes(res.bytes)})`,
        );
      } else {
        const res = await databaseApi.restoreEncryptedDBBackupV2(active.id, targetPath, selectedRef, confirmProd);
        onLog?.('backup', 'ok', `Restored ${res.statements} statements via OS keyring (${res.durationMs} ms)`);
      }
      onDone?.(active.id);
      onClose();
    } catch (err) {
      errMsg = String(err);
      onLog?.('backup', 'err', errMsg);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog
  {open}
  onClose={() => !busy && onClose()}
  title={mode === 'export' ? 'Stream DEV0ENC2 backup' : 'Restore via OS keyring'}
  description={active
    ? `${mode === 'export' ? 'Chunked AEAD export from' : 'DEV0ENC1 / DEV0ENC2 streaming restore into'} "${active.label}" [${active.env}]`
    : 'OS keyring encrypted backup'}
  width="520px"
  dismissible={!busy}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      submit();
    }}
  >
    <UiFormField
      label="OS keyring passphrase reference"
      forId="enc2-ref"
      required
      hint="Stored exclusively in the OS keyring. Never persisted in SQLite or config."
    >
      {#snippet headerRight()}
        <div class="row-gap-sm">
          <UiButton size="sm" variant="ghost" disabled={busy} onclick={() => (addingRef = !addingRef)}>
            {addingRef ? 'Cancel key' : '+ New key'}
          </UiButton>
          {#if selectedStandalone && !addingRef}
            <UiButton
              size="sm"
              variant="ghost"
              className="danger"
              disabled={busy}
              onclick={() => void deleteSelectedStandaloneRef()}
            >
              Delete key
            </UiButton>
          {/if}
        </div>
      {/snippet}
      {#if addingRef}
        <div class="stack-sm key-box">
          <input
            class="ui-input"
            type="text"
            placeholder="Key label (e.g. Monthly Archive)"
            disabled={savingRef}
            bind:value={newRefLabel}
          />
          <div class="row-gap-sm">
            <input
              class="ui-input flex-1"
              type="password"
              autocomplete="new-password"
              placeholder="Passphrase…"
              disabled={savingRef}
              bind:value={newRefPass}
            />
            <UiButton
              size="sm"
              variant="primary"
              loading={savingRef}
              disabled={savingRef}
              onclick={() => void saveNewRef()}
            >
              Save key
            </UiButton>
          </div>
        </div>
      {:else if loadingRefs}
        <span class="muted">Loading keyring references…</span>
      {:else if refItems.length === 0}
        <div class="inline-banner warn">
          <span>No keyring keys yet. Click “+ New key” to save a passphrase in your OS keyring.</span>
        </div>
      {:else}
        <UiSelect
          items={refItems}
          value={selectedRef}
          onValueChange={(v) => (selectedRef = v)}
          ariaLabel="Keyring passphrase reference"
        />
      {/if}
    </UiFormField>

    <UiFormField label="Backup file (.sql.gz.enc)" forId="enc2-path" required>
      <div class="row-gap-sm">
        <input
          id="enc2-path"
          class="ui-input mono flex-1"
          type="text"
          disabled={busy}
          placeholder="Select backup.sql.gz.enc…"
          bind:value={filePath}
          onblur={() => mode === 'restore' && void inspectFile(filePath)}
        />
        <UiButton size="sm" disabled={busy} onclick={() => void pickPath()}>Browse…</UiButton>
      </div>
    </UiFormField>

    {#if mode === 'restore' && headerInfo}
      <div class="inline-banner ok">
        <span class="mono">
          {headerInfo.format} · {formatBytes(headerInfo.sizeBytes)}{headerInfo.chunkSize
            ? ` · chunk ${formatBytes(headerInfo.chunkSize)}`
            : ''}
        </span>
      </div>
    {/if}

    {#if mode === 'export'}
      <label class="row-gap-sm check-row">
        <input type="checkbox" bind:checked={includeDrop} disabled={busy} />
        <span>Include DROP TABLE IF EXISTS statements</span>
      </label>
    {/if}

    {#if errMsg}<div class="field-error" role="alert">{errMsg}</div>{/if}

    <div class="form-actions">
      <UiButton disabled={busy} onclick={onClose}>Cancel</UiButton>
      <UiButton
        variant={mode === 'restore' && activeIsProd ? 'danger' : 'primary'}
        type="submit"
        disabled={busy || !active || !selectedRef || (mode === 'restore' && active.readOnly)}
        loading={busy}
      >
        {busy ? (mode === 'export' ? 'Exporting…' : 'Restoring…') : mode === 'export' ? 'Export DEV0ENC2' : 'Restore'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<UiAlertDialog
  open={prodConfirmOpen}
  title="Restore encrypted backup to production?"
  description={`Stream-decrypt and import "${filePath.split(/[/\\]/).pop() ?? filePath}" into production connection "${active?.label ?? ''}"?`}
  onClose={() => (prodConfirmOpen = false)}
>
  {#snippet actions()}
    <UiButton onclick={() => (prodConfirmOpen = false)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void execute(true)}>Restore to production</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .check-row {
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .key-box {
    padding: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }
</style>
