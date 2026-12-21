<script lang="ts">
  import type { ModuleSpec } from '../../lib/moduleTypes';
  import type { Config, Paths } from '../../lib/types';
  import SettingsAiMcpTab from './SettingsAiMcpTab.svelte';
  import SettingsAppearanceTab from './SettingsAppearanceTab.svelte';
  import SettingsGeneralTab from './SettingsGeneralTab.svelte';
  import SettingsModulesTab from './SettingsModulesTab.svelte';
  import SettingsPathsPanel from './SettingsPathsPanel.svelte';
  import SettingsSafetyPanel from './SettingsSafetyPanel.svelte';
  import type { SettingsTab } from './settingsHelpers';

  interface ConfirmSpec {
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
  }

  interface Props {
    tab: SettingsTab;
    draft: Config;
    paths: Paths;
    version: string;
    platform: string;
    goVersion: string;
    modules: ModuleSpec[];
    osAutostart: boolean | null;
    secretsStatus: string;
    isNonLoopbackBind: boolean;
    fontSizeDraft: string;
    fontSizeError: string;
    accentError: string;
    tldError: string;
    bindError: string;
    dnsPortDraft: string;
    dnsPortError: string;
    proxyHttpPortDraft: string;
    proxyHttpPortError: string;
    proxyHttpsPortDraft: string;
    proxyHttpsPortError: string;
    remotesTimeoutDraft: string;
    remotesTimeoutError: string;
    daemonIdleDraft: string;
    daemonIdleError: string;
    retentionDraft: string;
    retentionError: string;
    onDraftChange: (next: Config) => void;
    onDaemonIdleInput: (val: string) => void;
    onFontSizeInput: (val: string) => void;
    onScheduleAppearanceApply: () => void;
    onDnsPortInput: (val: string) => void;
    onProxyHttpPortInput: (val: string) => void;
    onProxyHttpsPortInput: (val: string) => void;
    onRemotesTimeoutInput: (val: string) => void;
    onRetentionDraftChange: (val: string) => void;
    onMergeServerFields: (next: Config, fields: Array<keyof Config>) => void;
    onImported: (next: Config) => Promise<void>;
    onExportPlainProfile: () => void;
    onReplaceConfig: (next: Config) => Promise<void>;
    onToggleModule: (id: string) => void;
    onResetKeybindings: () => void;
    onKeybindingChange: (k: string, v: string) => void;
    onRequestQuitApp: () => void;
    onConfirm: (spec: ConfirmSpec) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    tab,
    draft,
    paths,
    version,
    platform,
    goVersion,
    modules,
    osAutostart,
    secretsStatus,
    isNonLoopbackBind,
    fontSizeDraft,
    fontSizeError,
    accentError,
    tldError,
    bindError,
    dnsPortDraft,
    dnsPortError,
    proxyHttpPortDraft,
    proxyHttpPortError,
    proxyHttpsPortDraft,
    proxyHttpsPortError,
    remotesTimeoutDraft,
    remotesTimeoutError,
    daemonIdleDraft,
    daemonIdleError,
    retentionDraft,
    retentionError,
    onDraftChange,
    onDaemonIdleInput,
    onFontSizeInput,
    onScheduleAppearanceApply,
    onDnsPortInput,
    onProxyHttpPortInput,
    onProxyHttpsPortInput,
    onRemotesTimeoutInput,
    onRetentionDraftChange,
    onMergeServerFields,
    onImported,
    onExportPlainProfile,
    onReplaceConfig,
    onToggleModule,
    onResetKeybindings,
    onKeybindingChange,
    onRequestQuitApp,
    onConfirm,
    onLog,
  }: Props = $props();
</script>

{#if tab === 'general'}
  <SettingsGeneralTab
    {draft}
    {paths}
    {version}
    {platform}
    {goVersion}
    {osAutostart}
    {secretsStatus}
    {daemonIdleDraft}
    {daemonIdleError}
    {onDraftChange}
    {onDaemonIdleInput}
    {onRequestQuitApp}
    {onLog}
  />
{:else if tab === 'appearance'}
  <SettingsAppearanceTab
    {draft}
    {fontSizeDraft}
    {fontSizeError}
    {accentError}
    {onDraftChange}
    {onFontSizeInput}
    {onScheduleAppearanceApply}
  />
{:else if tab === 'stack'}
  <SettingsPathsPanel
    {draft}
    {isNonLoopbackBind}
    {tldError}
    {bindError}
    {dnsPortDraft}
    {dnsPortError}
    {proxyHttpPortDraft}
    {proxyHttpPortError}
    {proxyHttpsPortDraft}
    {proxyHttpsPortError}
    {remotesTimeoutDraft}
    {remotesTimeoutError}
    {onDraftChange}
    {onDnsPortInput}
    {onProxyHttpPortInput}
    {onProxyHttpsPortInput}
    {onRemotesTimeoutInput}
    {onMergeServerFields}
    {onImported}
    {onConfirm}
    {onLog}
  />
{:else if tab === 'security'}
  <SettingsSafetyPanel
    {draft}
    {retentionDraft}
    {retentionError}
    {onDraftChange}
    {onRetentionDraftChange}
    {onExportPlainProfile}
    {onReplaceConfig}
    {onConfirm}
    {onLog}
  />
{:else if tab === 'ai'}
  <SettingsAiMcpTab {draft} {onDraftChange} {onLog} />
{:else if tab === 'modules'}
  <SettingsModulesTab {draft} {modules} {onToggleModule} {onResetKeybindings} {onKeybindingChange} />
{/if}
