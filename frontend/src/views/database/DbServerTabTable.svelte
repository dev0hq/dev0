<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { ServerKV, ServerProcess, ServerUser } from '../../modules/database/api';

  type ServerSubTab = 'processes' | 'variables' | 'status' | 'users';

  interface Props {
    subTab: ServerSubTab;
    loading: boolean;
    isEmpty: boolean;
    readOnly: boolean;
    processes: ServerProcess[];
    filteredKV: ServerKV[];
    users: ServerUser[];
    onKill: (proc: ServerProcess) => void;
  }

  let { subTab, loading, isEmpty, readOnly, processes, filteredKV, users, onKill }: Props = $props();
</script>

<div class="srv-body">
  {#if loading && isEmpty}
    <div class="stack-sm srv-skel">
      <div class="skel skel-row"></div>
      <div class="skel skel-row"></div>
      <div class="skel skel-row"></div>
    </div>
  {:else if subTab === 'processes'}
    {#if processes.length === 0}
      <UiEmptyState centered icon="cpu" title="No active processes" description="No active client sessions." />
    {:else}
      <div class="wb-scroll">
        <table class="data-grid srv-table">
          <thead>
            <tr>
              <th>ID</th><th>User</th><th>Host</th><th>Database</th><th>Command</th>
              <th class="num-col">Time (s)</th><th>State</th><th>Query</th><th class="num-col">Action</th>
            </tr>
          </thead>
          <tbody>
            {#each processes as proc (proc.id)}
              <tr>
                <td class="mono">{proc.id}</td><td class="mono">{proc.user || '—'}</td>
                <td class="mono muted">{proc.host || '—'}</td><td class="mono">{proc.database || '—'}</td>
                <td class="mono">{proc.command || '—'}</td><td class="mono num-col">{proc.timeSec}</td>
                <td class="muted">{proc.state || '—'}</td>
                <td class="mono query-cell" title={proc.query}>{proc.query || '—'}</td>
                <td class="num-col">
                  <UiButton
                    size="sm"
                    variant="ghost"
                    disabled={readOnly || !proc.id}
                    title={readOnly ? 'Disabled in read-only mode' : `Terminate query ${proc.id}`}
                    onclick={() => onKill(proc)}
                  >
                    Kill Query
                  </UiButton>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {:else if subTab !== 'users'}
    {#if filteredKV.length === 0}
      <UiEmptyState centered icon="search" title={`No matching ${subTab}`} description="Try clearing the filter." />
    {:else}
      <div class="wb-scroll">
        <table class="data-grid srv-table">
          <thead><tr><th>Name</th><th>Value</th><th>Category</th></tr></thead>
          <tbody>
            {#each filteredKV as row (row.name)}
              <tr>
                <td class="mono name-cell">{row.name}</td>
                <td class="mono val-cell">{row.value}</td>
                <td class="muted">{row.category || '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {:else if users.length === 0}
    <UiEmptyState centered icon="key" title="No users returned" description="Insufficient privileges to list roles." />
  {:else}
    <div class="wb-scroll">
      <table class="data-grid srv-table">
        <thead><tr><th>Name</th><th>Host</th><th>Superuser</th><th>Can login</th><th>Grants</th></tr></thead>
        <tbody>
          {#each users as u (`${u.name}@${u.host ?? ''}`)}
            <tr>
              <td class="mono name-cell">{u.name}</td>
              <td class="mono muted">{u.host || '—'}</td>
              <td><span class={['badge mono', { warn: Boolean(u.superuser) }]}>{u.superuser ? 'Yes' : 'No'}</span></td>
              <td><span class="badge mono">{u.canLogin ? 'Yes' : 'No'}</span></td>
              <td class="mono val-cell">{u.grants || '—'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<style>
  .srv-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .srv-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg);
  }
  .num-col {
    text-align: right;
    white-space: nowrap;
  }
  .name-cell {
    color: var(--text);
    font-weight: 600;
    white-space: nowrap;
  }
  .val-cell {
    overflow-wrap: anywhere;
    max-width: 560px;
  }
  .query-cell {
    max-width: 360px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .srv-skel {
    padding: 12px 14px;
  }
  .skel-row {
    height: 24px;
  }
</style>
