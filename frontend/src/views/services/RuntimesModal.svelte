<script lang="ts">
  import { UiButton, UiDialog, UiTabs, type UiTabItem } from '../../components/ui';
  import type { PHPVersion } from '../../lib/types';
  import NodeRuntimesPanel, { type ComposerStatus, type NodeVersion } from './NodeRuntimesPanel.svelte';
  import PhpExtensionsPanel, { type PHPABI, type PHPExtensionDLL } from './PhpExtensionsPanel.svelte';

  interface Props {
    open: boolean;
    nodeVersions: NodeVersion[];
    composerStatus: ComposerStatus | null;
    phpVersions: PHPVersion[];
    selectedPHPDir: string;
    phpABI: PHPABI | null;
    phpDLLs: PHPExtensionDLL[];
    loading?: boolean;
    nodeLoading?: boolean;
    phpLoading?: boolean;
    busy?: string;
    error?: string;
    nodeError?: string;
    phpError?: string;
    initialTab?: 'node' | 'php';
    onSelectPHPDir: (dir: string) => void;
    onRefreshNode: () => void;
    onInstallComposer: (expectedSHA256: string) => void;
    onRefreshPHP: () => void;
    onInstallDLL: (phpDir: string, sourcePath: string, enableInIni: boolean) => void;
    onClose: () => void;
  }

  let {
    open,
    nodeVersions,
    composerStatus,
    phpVersions,
    selectedPHPDir,
    phpABI,
    phpDLLs,
    loading = false,
    nodeLoading,
    phpLoading,
    busy = '',
    error = '',
    nodeError,
    phpError,
    initialTab = 'node',
    onSelectPHPDir,
    onRefreshNode,
    onInstallComposer,
    onRefreshPHP,
    onInstallDLL,
    onClose,
  }: Props = $props();

  let activeTab = $state<'node' | 'php'>('node');

  $effect(() => {
    if (open) {
      activeTab = initialTab;
    }
  });

  const tabItems = $derived<UiTabItem[]>([
    { id: 'node', label: 'Node & Composer', icon: 'cpu', count: nodeVersions.length },
    { id: 'php', label: 'PHP Extensions', icon: 'plug', count: phpDLLs.length },
  ]);
</script>

<UiDialog
  {open}
  {onClose}
  title="Runtimes & Extensions"
  description="Inspect local Node.js versions, manage Composer PHAR, and install ABI-checked PHP extension DLLs."
  level="modal"
  width="660px"
  padding="20px"
  dismissible={busy === ''}
>
  <div class="rt-modal stack">
    <UiTabs
      items={tabItems}
      value={activeTab}
      variant="underline"
      size="sm"
      ariaLabel="Runtime manager tabs"
      onValueChange={(next) => (activeTab = next === 'php' ? 'php' : 'node')}
    />

    {#if activeTab === 'node'}
      <NodeRuntimesPanel
        {nodeVersions}
        {composerStatus}
        loading={nodeLoading ?? loading}
        {busy}
        error={nodeError ?? error}
        onRefresh={onRefreshNode}
        {onInstallComposer}
      />
    {:else}
      <PhpExtensionsPanel
        {phpVersions}
        {selectedPHPDir}
        abi={phpABI}
        dlls={phpDLLs}
        loading={phpLoading ?? loading}
        {busy}
        error={phpError ?? error}
        {onSelectPHPDir}
        onRefresh={onRefreshPHP}
        {onInstallDLL}
      />
    {/if}

    <div class="form-actions">
      <UiButton disabled={busy !== ''} onclick={onClose}>Close</UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .rt-modal {
    gap: 14px;
    min-width: 0;
  }
</style>
