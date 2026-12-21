<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiSafeModeBadge,
    UiSelect,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';
  import type { RedisKeyspaceDB } from '../../modules/redis/api';

  interface Props {
    activeConn: DBConnection | null;
    safeModeDefault: boolean;
    connMenuItems: UiMenuItem[];
    errMsg: string;
    mainPaneMode: 'explorer' | 'stats';
    onMainPaneModeChange: (mode: 'explorer' | 'stats') => void;
    activeDbIndex?: number;
    keyspaceDbs?: RedisKeyspaceDB[];
    onSelectDb?: (dbIndex: number) => void;
    onNewKey: () => void;
    onDismissErr: () => void;
  }

  const MODE_TABS = [
    { id: 'explorer', label: 'Explorer' },
    { id: 'stats', label: 'Stats & Slowlog' },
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
    activeConn?.env === 'production' ? 'err' : activeConn?.env === 'staging' ? 'warn' : 'ok',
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
      <span class="mono muted truncate meta-host">
        {#if activeMode === 'sentinel'}
          sentinel:{activeConn.masterName || '?'}
        {:else if activeMode === 'cluster'}
          cluster ({activeConn.clusterAddrs?.length || 1} seeds)
        {:else}
          {activeConn.host}:{activeConn.port}
        {/if}
      </span>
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
      {#if activeConn.sshHostId}
        <span class="mono muted meta-tag">SSH</span>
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
      onValueChange={(v) => onMainPaneModeChange(v as 'explorer' | 'stats')}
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

{#if activeConn?.readOnly || activeConn?.env === 'production'}
  <div class="inline-banner {activeConn.env === 'production' ? 'err' : 'warn'}">
    <span>
      {#if activeConn.env === 'production'}
        {activeConn.readOnly
          ? 'Production Redis (read-only locked). Mutating commands are blocked.'
          : 'Production Redis (writes unlocked). Mutating commands require confirmation.'}
      {:else}
        Read-only lock active. Only commands in the read-only allowlist can run.
      {/if}
    </span>
    <span class="mono banner-tag">
      {activeConn.env === 'production' && activeConn.readOnly ? 'PROD RO' : activeConn.readOnly ? 'RO' : 'PROD'}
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
  .meta-host {
    font-size: 0.8571rem;
  }
  .meta-tag {
    font-size: 0.7857rem;
    flex: none;
  }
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
