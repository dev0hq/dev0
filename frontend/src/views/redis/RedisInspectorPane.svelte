<script lang="ts">
  import { UiButton, UiDropdownMenu, UiMetaRow, UiTabs, type UiMenuItem } from '../../components/ui';
  import type { RedisKeyDetail } from '../../lib/types';
  import type { RedisConnection } from '../../modules/redis/api';
  import RedisStreamsPanel from './RedisStreamsPanel.svelte';
  import RedisProbabilisticPanel from './RedisProbabilisticPanel.svelte';
  import RedisPubSubPanel from './RedisPubSubPanel.svelte';
  import RedisValuePane from './RedisValuePane.svelte';
  import RedisConsolePane from './RedisConsolePane.svelte';
  import { formatTTL, INSPECTOR_TABS, type RedisInspectorTab } from './redisHelpers';

  interface Props {
    inspectorTab: RedisInspectorTab;
    activeConn: RedisConnection | null;
    selectedId: string;
    detail: RedisKeyDetail | null;
    inspecting: boolean;
    renameVal: string;
    ttlVal: string;
    cliCmd: string;
    cliOut: string;
    cliRunning: boolean;
    cliHistory: string[];
    keyMenuItems: UiMenuItem[];
    onTabChange: (tab: RedisInspectorTab) => void;
    onRefreshKey: (key: string) => void;
    onCopy: (text: string, msg: string) => void;
    onClearCliOut: () => void;
    onRenameValChange: (val: string) => void;
    onTtlValChange: (val: string) => void;
    onRename: () => void;
    onUpdateTTL: () => void;
    onCliCmdChange: (val: string) => void;
    onRunCli: (explicit?: string) => void;
    onLoadServerInfo: () => void;
    onLoadSlowLog: () => void;
    onClearHistory: () => void;
    onCliKeydown: (e: KeyboardEvent) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    inspectorTab,
    activeConn,
    selectedId,
    detail,
    inspecting,
    renameVal,
    ttlVal,
    cliCmd,
    cliOut,
    cliRunning,
    cliHistory,
    keyMenuItems,
    onTabChange,
    onRefreshKey,
    onCopy,
    onClearCliOut,
    onRenameValChange,
    onTtlValChange,
    onRename,
    onUpdateTTL,
    onCliCmdChange,
    onRunCli,
    onLoadServerInfo,
    onLoadSlowLog,
    onClearHistory,
    onCliKeydown,
    onGuardMutation,
    onLog,
  }: Props = $props();

  const detailTTL = $derived(detail ? formatTTL(detail.ttlMs) : null);
</script>

<section class="wb-pane redis-main">
  <div class="wb-pane-head redis-tabs-head">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Redis inspector tabs"
      items={INSPECTOR_TABS}
      value={inspectorTab}
      onValueChange={(v) => onTabChange(v as RedisInspectorTab)}
    />
    {#if inspectorTab === 'value' && detail && detailTTL}
      <div class="row-gap-sm min-w-0">
        <UiMetaRow mono items={[detail.type, `TTL ${detailTTL.text}`]} />
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={inspecting}
          title="Refresh key"
          ariaLabel="Refresh key"
          onclick={() => detail && onRefreshKey(detail.key)}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="copy"
          title="Copy value"
          ariaLabel="Copy value"
          onclick={() => detail && onCopy(detail.value, 'Value copied')}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Key actions"
          items={keyMenuItems}
        />
      </div>
    {:else if inspectorTab === 'console' && cliOut}
      <div class="row-gap-sm">
        <UiButton
          variant="icon"
          size="sm"
          icon="copy"
          title="Copy output"
          ariaLabel="Copy CLI output"
          onclick={() => onCopy(cliOut, 'CLI output copied')}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="eraser"
          title="Clear output"
          ariaLabel="Clear CLI output"
          onclick={onClearCliOut}
        />
      </div>
    {/if}
  </div>

  {#if inspectorTab === 'value'}
    <RedisValuePane
      {activeConn}
      {detail}
      {inspecting}
      {renameVal}
      {ttlVal}
      {onRenameValChange}
      {onTtlValChange}
      {onRename}
      {onUpdateTTL}
      {onRefreshKey}
      {onCopy}
      {onLog}
      {onGuardMutation}
    />
  {:else if inspectorTab === 'console'}
    <RedisConsolePane
      {selectedId}
      {cliCmd}
      {cliOut}
      {cliRunning}
      {cliHistory}
      {onCliCmdChange}
      {onRunCli}
      {onLoadServerInfo}
      {onLoadSlowLog}
      {onClearHistory}
      {onCliKeydown}
    />
  {:else if inspectorTab === 'streams'}
    <RedisStreamsPanel
      conn={activeConn}
      initialKey={detail?.type === 'stream' ? detail.key : ''}
      {onLog}
      {onGuardMutation}
    />
  {:else if inspectorTab === 'prob'}
    <RedisProbabilisticPanel conn={activeConn} {onLog} {onGuardMutation} />
  {:else if inspectorTab === 'pubsub'}
    <RedisPubSubPanel conn={activeConn} {onLog} {onGuardMutation} />
  {/if}
</section>

<style>
  .redis-main {
    height: 100%;
  }
  .redis-tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
</style>
