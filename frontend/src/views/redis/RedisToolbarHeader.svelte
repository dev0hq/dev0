<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiMetaRow,
    UiSafeModeBadge,
    UiSelect,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { RedisConnection, RedisKeyspaceDB } from '../../modules/redis/api';

  interface Props {
    activeConn: RedisConnection | null;
    safeModeDefault: boolean;
    connMenuItems: UiMenuItem[];
    errMsg: string;
    mainPaneMode: 'explorer' | 'stats' | 'lua' | 'memory' | 'snapshots';
    onMainPaneModeChange: (mode: 'explorer' | 'stats' | 'lua' | 'memory' | 'snapshots') => void;
    activeDbIndex?: number;
    keyspaceDbs?: RedisKeyspaceDB[];
    onSelectDb?: (dbIndex: number) => void;
    onNewKey: () => void;
    onDismissErr: () => void;
  }

  const MODE_TABS = [
    { id: 'explorer', label: 'Explorer' },
    { id: 'stats', label: 'Stats & Slowlog' },
    { id: 'lua', label: 'Lua & Pipeline' },
    { id: 'memory', label: 'Memory & Monitor' },
    { id: 'snapshots', label: 'Snapshots' },
  ];

  let {
    activeConn,
    safeModeDefault,
    connMenuItems,
    errMsg,
    mainPaneMode,
    onMainPaneModeChange,
    activeDbIndex = 0,
    keyspaceDbs = [],
    onSelectDb,
    onNewKey,
    onDismissErr,
  }: Props = $props();

  const activeMode = $derived(
    activeConn?.mode === 'sentinel' || activeConn?.mode === 'cluster' ? activeConn.mode : 'standalone',
  );
  const activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    isProdEnv(activeConn?.env) ? 'err' : activeConn?.env === 'staging' ? 'warn' : 'ok',
  );
  const dbSelectItems = $derived.by<UiSelectItem[]>(() => {
    const counts = new Map<number, number>();
    for (const item of keyspaceDbs) counts.set(item.db, item.keys);
    return Array.from({ length: 16 }, (_, idx) => {
      const n = counts.get(idx);
      return { value: String(idx), label: n !== undefined ? `db${idx} (${n})` : `db${idx}` };
    });
  });
</script>

<UiToolbar title="Redis">
  {#snippet meta()}
    {#if activeConn}
      <UiStatusDot tone={activeEnvTone} label={activeConn.label} title={activeConn.env} />
      <UiMetaRow
        mono
        items={[
          activeMode === 'sentinel'
            ? `sentinel:${activeConn.masterName || '?'}`
            : activeMode === 'cluster'
              ? `cluster (${activeConn.clusterAddrs?.length || 1} seeds)`
              : `${activeConn.host}:${activeConn.port}`,
          activeConn.sshHostId ? 'SSH' : null,
        ]}
      />
      {#if activeMode !== 'cluster' && onSelectDb}
        <UiSelect
          compact
          ariaLabel="Logical Redis database"
          items={dbSelectItems}
          value={String(activeDbIndex)}
          onValueChange={(v) => onSelectDb(Number(v) || 0)}
          className="redis-db-select"
        />
      {/if}
    {:else}
      <span class="muted">No connection</span>
    {/if}
  {/snippet}
  {#snippet center()}
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Redis pane mode"
      items={MODE_TABS}
      value={mainPaneMode}
      onValueChange={(v) => onMainPaneModeChange(v as 'explorer' | 'stats' | 'lua' | 'memory' | 'snapshots')}
    />
  {/snippet}
  {#snippet actions()}
    <UiSafeModeBadge enabled={safeModeDefault} detail={safeModeDefault ? 'KEYS * and FLUSH disabled' : undefined} />
    {#if activeConn && !activeConn.readOnly}
      <UiButton size="sm" icon="plus" onclick={onNewKey}>Set key</UiButton>
    {/if}
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      align="end"
      ariaLabel="Redis actions"
      items={connMenuItems}
    />
  {/snippet}
</UiToolbar>

{#if activeConn?.readOnly || isProdEnv(activeConn?.env)}
  <div class="inline-banner {isProdEnv(activeConn?.env) ? 'err' : 'warn'}">
    <span>
      {#if isProdEnv(activeConn?.env)}
        {activeConn?.readOnly
          ? 'Production Redis (read-only locked). Mutating commands are blocked.'
          : 'Production Redis (writes unlocked). Mutating commands require confirmation.'}
      {:else}
        Read-only lock active. Only commands in the read-only allowlist can run.
      {/if}
    </span>
    <span class="mono banner-tag">
      {isProdEnv(activeConn?.env) && activeConn?.readOnly ? 'PROD RO' : activeConn?.readOnly ? 'RO' : 'PROD'}
    </span>
  </div>
{/if}

{#if errMsg}
  <div class="inline-banner err" role="alert">
    <span class="err-text">{errMsg}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={onDismissErr} />
  </div>
{/if}

<style>
  :global(.redis-db-select) {
    min-width: 78px;
    max-width: 120px;
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
