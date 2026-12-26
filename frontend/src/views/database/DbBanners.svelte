<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { PluginInfo } from '../../modules/plugins/api';
  import PluginDbQueryDrawer from '../../modules/plugins/PluginDbQueryDrawer.svelte';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    loadErr: string;
    active: DBConnection | null;
    dropNotice: string;
    pluginDbOpen: boolean;
    dbDriverPlugins: PluginInfo[];
    onRetry: () => void;
    onClosePluginDb: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { loadErr, active, dropNotice, pluginDbOpen, dbDriverPlugins, onRetry, onClosePluginDb, onLog }: Props = $props();
</script>

{#if loadErr}
  <div class="inline-banner err">
    <span class="truncate">Failed to load database state: {loadErr}</span>
    <UiButton size="sm" onclick={onRetry}>Retry</UiButton>
  </div>
{/if}

{#if active?.readOnly || isProdEnv(active?.env)}
  <div class="inline-banner {isProdEnv(active?.env) ? 'err' : 'warn'}">
    <span>
      {#if isProdEnv(active?.env)}
        {active?.readOnly
          ? 'Production connection (read-only locked). Safe Mode blocks writes and DDL.'
          : 'Production connection (writes unlocked). Safe Mode blocks unguarded writes and DDL.'}
      {:else}
        Read-only lock active. Safe Mode blocks writes and DDL.
      {/if}
    </span>
    <span class="mono banner-tag">
      {isProdEnv(active?.env) && active?.readOnly ? 'PROD RO' : active?.readOnly ? 'RO' : 'PROD'}
    </span>
  </div>
{/if}

{#if dropNotice}
  <div class="inline-banner warn">{dropNotice}</div>
{/if}

{#if pluginDbOpen && dbDriverPlugins.length > 0}
  <div class="db-plugin-drawer-wrap">
    <PluginDbQueryDrawer plugin={null} plugins={dbDriverPlugins} onClose={onClosePluginDb} {onLog} />
  </div>
{/if}

<style>
  .db-plugin-drawer-wrap {
    padding: 8px 12px 0;
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
</style>
