<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import type { Config } from '../../lib/types';
  import SettingsKnownHostsSection from './SettingsKnownHostsSection.svelte';

  interface Props {
    draft: Config;
    retentionDraft: string;
    retentionError?: string;
    cryptoPass: string;
    cryptoBlob: string;
    knownHostsText: string;
    knownHostsLoading?: boolean;
    knownHostsError?: string;
    onDraftChange: (next: Config) => void;
    onRetentionDraftChange: (v: string) => void;
    onPruneBackups: () => void;
    onCryptoPassChange: (v: string) => void;
    onCryptoBlobChange: (v: string) => void;
    onExportPlainProfile: () => void;
    onExportEncrypted: () => void;
    onConfirmImport: () => void;
    onReloadKnownHosts: () => void;
    onRevokeKnownHost: (rawLine: string, hostLabel: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const BACKUP_SCHEDULE_ITEMS: UiSelectItem[] = [
    { value: 'off', label: 'Off (manual only)' },
    { value: 'hourly', label: 'Every hour (local DBs)' },
    { value: 'daily', label: 'Daily (local DBs)' },
  ];

  let {
    draft,
    retentionDraft,
    retentionError = '',
    cryptoPass,
    cryptoBlob,
    knownHostsText,
    knownHostsLoading = false,
    knownHostsError = '',
    onDraftChange,
    onRetentionDraftChange,
    onPruneBackups,
    onCryptoPassChange,
    onCryptoBlobChange,
    onExportPlainProfile,
    onExportEncrypted,
    onConfirmImport,
    onReloadKnownHosts,
    onRevokeKnownHost,
    onLog,
  }: Props = $props();

  let showPass = $state(false);

  function patch(fields: Partial<Config>) {
    onDraftChange({ ...draft, ...fields });
  }

  async function copyBlob() {
    if (!cryptoBlob) return;
    const ok = await copyText(cryptoBlob);
    onLog('profile', ok ? 'ok' : 'warn', ok ? 'Copied encrypted profile bundle.' : 'Clipboard write failed.');
  }

  async function saveBlobFile() {
    if (!cryptoBlob) return;
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Save encrypted profile bundle',
        'dev0-profile.dev0profile',
        'dev0 Encrypted Profile',
        '*.dev0profile;*.json',
        cryptoBlob,
      );
      if (saved) onLog('profile', 'ok', `Saved encrypted bundle to ${saved}`);
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Database and Redis safety</h2>
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Enable Safe Mode by default</span>
        <span class="check-row-desc">
          Blocks unguarded DELETE/UPDATE without WHERE, DROP/TRUNCATE, Redis FLUSHALL/FLUSHDB, and blocking KEYS *.
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.safeModeDefault}
        onchange={(e) => patch({ safeModeDefault: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField
        label="Backup retention count (1–100)"
        forId="settings-retention"
        error={retentionError || undefined}
      >
        <input
          id="settings-retention"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(retentionError)}
          value={retentionDraft}
          oninput={(e) => onRetentionDraftChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField label="Automatic backup schedule" forId="settings-backup-schedule">
        <UiSelect
          id="settings-backup-schedule"
          items={BACKUP_SCHEDULE_ITEMS}
          value={draft.backupSchedule ?? 'off'}
          fullWidth
          onValueChange={(v) => patch({ backupSchedule: v })}
        />
      </UiFormField>
    </div>
    <div class="row-wrap">
      <UiButton variant="ghost" className="quiet-danger" size="sm" icon="trash" onclick={onPruneBackups}>
        Prune old backups now
      </UiButton>
    </div>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Log rotation</h2>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField label="Log rotate max size (MB)" forId="settings-log-max-mb">
        <input
          id="settings-log-max-mb"
          class="ui-input mono"
          type="number"
          min="1"
          max="512"
          value={draft.logRotateMaxMb ?? 10}
          oninput={(e) => {
            const n = Number((e.currentTarget as HTMLInputElement).value);
            if (Number.isFinite(n) && n >= 1 && n <= 512) patch({ logRotateMaxMb: Math.round(n) });
          }}
        />
      </UiFormField>
      <UiFormField label="Rotated log backups kept" forId="settings-log-keep">
        <input
          id="settings-log-keep"
          class="ui-input mono"
          type="number"
          min="1"
          max="20"
          value={draft.logRotateKeep ?? 3}
          oninput={(e) => {
            const n = Number((e.currentTarget as HTMLInputElement).value);
            if (Number.isFinite(n) && n >= 1 && n <= 20) patch({ logRotateKeep: Math.round(n) });
          }}
        />
      </UiFormField>
    </div>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Profile export &amp; encrypted sync</h2>
    <UiButton size="sm" variant="ghost" icon="download" onclick={onExportPlainProfile}>
      Export secret-free JSON
    </UiButton>
  </div>
  <div class="section-body form-stack">
    <div class="path-picker">
      <input
        class="ui-input flex-1"
        type={showPass ? 'text' : 'password'}
        aria-label="Encrypted profile passphrase"
        autocomplete="new-password"
        placeholder="Passphrase (12+ characters required)"
        value={cryptoPass}
        oninput={(e) => onCryptoPassChange((e.currentTarget as HTMLInputElement).value)}
      />
      <UiButton size="sm" ariaPressed={showPass} onclick={() => (showPass = !showPass)}>
        {showPass ? 'Hide' : 'Show'}
      </UiButton>
      <UiButton size="sm" icon="upload" disabled={cryptoPass.length < 12} onclick={onExportEncrypted}>
        Export encrypted
      </UiButton>
      <UiButton
        size="sm"
        icon="download"
        disabled={cryptoPass.length < 12 || !cryptoBlob.trim()}
        onclick={onConfirmImport}
      >
        Import encrypted
      </UiButton>
    </div>
    <p class="form-hint">
      Length: <span class="mono">{cryptoPass.length}</span> characters (minimum 12). Cleared automatically after a successful
      export or import.
    </p>
    <textarea
      class="ui-textarea mono w-full blob-area"
      aria-label="Encrypted profile JSON bundle"
      spellcheck="false"
      placeholder="Paste encrypted .dev0profile JSON here to import, or click Export encrypted."
      value={cryptoBlob}
      oninput={(e) => onCryptoBlobChange((e.currentTarget as HTMLTextAreaElement).value)}></textarea>
    {#if cryptoBlob.trim()}
      <div class="row-wrap">
        <UiButton size="sm" icon="copy" onclick={() => void copyBlob()}>Copy bundle</UiButton>
        {#if coreApi.isDesktop()}
          <UiButton size="sm" icon="save" onclick={() => void saveBlobFile()}>Save file…</UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={() => onCryptoBlobChange('')}>Clear</UiButton>
      </div>
    {/if}
  </div>
</section>

<SettingsKnownHostsSection
  {knownHostsText}
  {knownHostsLoading}
  {knownHostsError}
  {onReloadKnownHosts}
  {onRevokeKnownHost}
  {onLog}
/>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    min-width: 180px;
  }
  .blob-area {
    min-height: 120px;
    resize: vertical;
  }
  .settings-section :global(.quiet-danger) {
    color: var(--red);
    opacity: 0.85;
  }
  .settings-section :global(.quiet-danger:hover:not(:disabled)),
  .settings-section :global(.quiet-danger:focus-visible:not(:disabled)) {
    opacity: 1;
    background: var(--red-bg);
    color: var(--red);
  }
</style>
