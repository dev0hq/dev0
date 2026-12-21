<script lang="ts">
  import { onMount } from 'svelte';
  import { coreApi } from '../../lib/coreApi';
  import type { Config } from '../../lib/types';
  import SettingsRemotesSection from './SettingsRemotesSection.svelte';
  import SettingsSafetyTab from './SettingsSafetyTab.svelte';
  import { DEFAULT_REMOTES_CONFIG } from './settingsHelpers';
  import { exportEncryptedBundle, importEncryptedBundle, pruneBackupsAndInvalidate } from './settingsActions';

  interface ConfirmSpec {
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
  }

  interface Props {
    draft: Config;
    retentionDraft: string;
    retentionError: string;
    remotesTimeoutDraft: string;
    remotesTimeoutError: string;
    onDraftChange: (next: Config) => void;
    onRetentionDraftChange: (val: string) => void;
    onRemotesTimeoutInput: (val: string) => void;
    onReplaceConfig: (next: Config) => Promise<void>;
    onConfirm: (spec: ConfirmSpec) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    draft,
    retentionDraft,
    retentionError,
    remotesTimeoutDraft,
    remotesTimeoutError,
    onDraftChange,
    onRetentionDraftChange,
    onRemotesTimeoutInput,
    onReplaceConfig,
    onConfirm,
    onLog,
  }: Props = $props();

  let knownHostsText = $state('');
  let knownHostsLoading = $state(false);
  let knownHostsError = $state('');
  let cryptoPass = $state('');
  let cryptoBlob = $state('');

  async function tryLog<T>(
    source: string,
    fn: () => Promise<T>,
    okMsg?: string | ((v: T) => string),
  ): Promise<T | undefined> {
    try {
      const val = await fn();
      if (okMsg) onLog(source, 'ok', typeof okMsg === 'function' ? okMsg(val) : okMsg);
      return val;
    } catch (err) {
      onLog(source, 'err', String(err));
      return undefined;
    }
  }

  async function loadKnownHosts() {
    knownHostsLoading = true;
    knownHostsError = '';
    try {
      knownHostsText = await coreApi.readKnownHosts();
    } catch (err) {
      knownHostsError = String(err);
      onLog('ssh', 'err', knownHostsError);
    } finally {
      knownHostsLoading = false;
    }
  }

  async function performExportEncrypted() {
    const blob = await tryLog('profile', () => exportEncryptedBundle(cryptoPass), 'Encrypted profile ready to copy');
    if (blob !== undefined) {
      cryptoBlob = blob;
      cryptoPass = '';
    }
  }

  function requestExportEncrypted() {
    if (cryptoPass.length < 12) {
      onLog('profile', 'warn', 'Passphrase must be at least 12 characters to export an encrypted profile');
      return;
    }
    if (cryptoBlob.trim()) {
      onConfirm({
        title: 'Overwrite existing encrypted bundle?',
        message: 'Replace the text currently in the bundle box with a freshly exported encrypted profile?',
        confirmLabel: 'Overwrite & export',
        danger: true,
        run: performExportEncrypted,
      });
      return;
    }
    void performExportEncrypted();
  }

  function requestImportEncrypted() {
    onConfirm({
      title: 'Import encrypted profile bundle?',
      message:
        'Importing this bundle replaces your current settings, saved SSH hosts, and database connections. Only import bundles you trust.',
      confirmLabel: 'Import bundle',
      danger: true,
      run: async () => {
        if (cryptoPass.length < 12 || !cryptoBlob.trim()) return;
        const next = await tryLog(
          'profile',
          () => importEncryptedBundle(cryptoBlob, cryptoPass),
          'Imported encrypted profile bundle',
        );
        if (next) {
          cryptoPass = '';
          await onReplaceConfig(next);
        }
      },
    });
  }

  onMount(() => void loadKnownHosts());
</script>

<SettingsSafetyTab
  {draft}
  {retentionDraft}
  {retentionError}
  {cryptoPass}
  {cryptoBlob}
  {knownHostsText}
  {knownHostsLoading}
  {knownHostsError}
  {onDraftChange}
  {onRetentionDraftChange}
  onPruneBackups={() =>
    onConfirm({
      title: 'Prune old database backups?',
      message: `Delete older backup snapshots beyond the latest ${draft.backupRetention} kept per database?`,
      confirmLabel: 'Prune backups',
      danger: true,
      run: async () => {
        await tryLog(
          'backup',
          pruneBackupsAndInvalidate,
          (n) => `pruned ${n} old snapshots (keeping ${draft.backupRetention})`,
        );
      },
    })}
  onCryptoPassChange={(v) => (cryptoPass = v)}
  onCryptoBlobChange={(v) => (cryptoBlob = v)}
  onExportEncrypted={requestExportEncrypted}
  onConfirmImport={requestImportEncrypted}
  onReloadKnownHosts={loadKnownHosts}
  onRevokeKnownHost={(rawLine, hostLabel) =>
    onConfirm({
      title: `Revoke host key for "${hostLabel}"?`,
      message: 'Removing this known_hosts entry forces re-verification the next time you connect.',
      detail: rawLine,
      confirmLabel: 'Revoke key',
      danger: true,
      run: async () => {
        await tryLog(
          'ssh',
          async () => (knownHostsText = await coreApi.removeKnownHost(rawLine)),
          `Revoked trusted key for ${hostLabel}`,
        );
      },
    })}
  {onLog}
/>
<SettingsRemotesSection
  {draft}
  {remotesTimeoutDraft}
  {remotesTimeoutError}
  {onRemotesTimeoutInput}
  onAllowAutoTunnelChange={(enabled) =>
    onDraftChange({
      ...draft,
      remotes: { ...DEFAULT_REMOTES_CONFIG, ...(draft.remotes ?? {}), allowAutoTunnel: enabled },
    })}
/>
