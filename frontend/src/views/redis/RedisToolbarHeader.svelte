<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiDropdownMenu, UiStatusDot, UiToolbar, UiTooltip, type UiMenuItem } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    activeConn: DBConnection | null;
    safeModeDefault: boolean;
    connMenuItems: UiMenuItem[];
    errMsg: string;
    onNewKey: () => void;
    onDismissErr: () => void;
  }

  let { activeConn, safeModeDefault, connMenuItems, errMsg, onNewKey, onDismissErr }: Props = $props();

  const activeMode = $derived(
    activeConn?.mode === 'sentinel' || activeConn?.mode === 'cluster' ? activeConn.mode : 'standalone',
  );
  const activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    activeConn?.env === 'production' ? 'err' : activeConn?.env === 'staging' ? 'warn' : 'ok',
  );
</script>

<UiToolbar title="Redis">
  {#snippet meta()}
    {#if activeConn}
      <UiStatusDot tone={activeEnvTone} label={activeConn.label} title={activeConn.env} />
      <span class="mono muted truncate">
        {#if activeMode === 'sentinel'}
          sentinel:{activeConn.masterName || '?'} · db{activeConn.databaseName || '0'}{activeConn.sshHostId
            ? ' · SSH'
            : ''}
        {:else if activeMode === 'cluster'}
          cluster ({activeConn.clusterAddrs?.length || 1} seeds) · db0{activeConn.sshHostId ? ' · SSH' : ''}
        {:else}
          {activeConn.host}:{activeConn.port}/db{activeConn.databaseName || '0'}{activeConn.sshHostId ? ' · SSH' : ''}
        {/if}
      </span>
    {:else}
      <span class="muted">No connection</span>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiTooltip content={safeModeDefault ? 'Safe Mode ON · KEYS * and FLUSH disabled' : 'Safe Mode OFF'} side="bottom">
      {#snippet child({ props })}
        <span {...props} class="safe-icon" class:safe-on={safeModeDefault} class:safe-off={!safeModeDefault}>
          <Icon name={safeModeDefault ? 'shield' : 'alert-triangle'} size={15} />
        </span>
      {/snippet}
    </UiTooltip>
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
      {activeConn.env === 'production' && activeConn.readOnly ? 'PROD · RO' : activeConn.readOnly ? 'RO' : 'PROD'}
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
  .safe-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 26px;
  }
  .safe-icon.safe-on {
    color: var(--teal);
  }
  .safe-icon.safe-off {
    color: var(--accent);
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
