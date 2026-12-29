<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { databaseApi } from '../../modules/database/api';
  import type { PlanDriftReport, PlanDriftSnapshot } from '../../../bindings/github.com/dev0hq/dev0/internal/db/models';

  interface Props {
    connId?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { connId = '', onLog }: Props = $props();

  const SUPPORTED_DRIFT_ENGINES = new Set(['sqlite', 'postgres', 'mysql', 'mariadb', 'mssql']);

  let supportedConns = $state<UiSelectItem[]>([]);
  let engineByConn = $state.raw<Record<string, string>>({});
  let selectedConnId = $state('');
  let label = $state('baseline');
  let queryName = $state('');
  let querySql = $state('');
  let baseline = $state.raw<PlanDriftSnapshot | null>(null);
  let alerts = $state.raw<PlanDriftReport[]>([]);
  let busy = $state(false);
  let errMsg = $state('');
  let reqSeq = 0;

  const activeConnId = $derived(connId || selectedConnId);
  const activeEngine = $derived((engineByConn[activeConnId] || 'sqlite').toLowerCase());

  async function loadMeta() {
    const seq = ++reqSeq;
    try {
      const [conns, alertList] = await Promise.all([
        databaseApi.listDBConnections().catch(() => []),
        databaseApi.listDBPlanDriftAlerts().catch(() => [] as PlanDriftReport[]),
      ]);
      if (seq !== reqSeq) return;
      const engMap: Record<string, string> = {};
      const items = conns
        .filter((c) => SUPPORTED_DRIFT_ENGINES.has(c.engine.toLowerCase()))
        .map((c) => {
          const eng = c.engine.toLowerCase();
          engMap[c.id] = eng;
          return { value: c.id, label: `${c.label || c.id} (${eng})` };
        });
      engineByConn = engMap;
      supportedConns = items;
      if (!connId && !selectedConnId && items.length > 0) selectedConnId = items[0].value;
      alerts = alertList;
      if (activeConnId) {
        const base = await databaseApi.getDBPlanDriftBaseline(activeConnId).catch(() => null);
        if (seq === reqSeq) baseline = base;
      }
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    }
  }

  async function loadBaseline(id: string) {
    if (!id) {
      baseline = null;
      return;
    }
    try {
      baseline = await databaseApi.getDBPlanDriftBaseline(id);
    } catch {
      baseline = null;
    }
  }

  $effect(() => {
    void loadMeta();
  });

  $effect(() => {
    const id = activeConnId;
    if (id) void loadBaseline(id);
  });

  function buildTrackedQueries() {
    const sql = querySql.trim();
    if (!sql) return [];
    return [
      {
        name: queryName.trim() || 'tracked_query',
        sql,
        plan: { engine: activeEngine, analyzed: false, flat: [], root: [] },
      },
    ];
  }

  async function saveBaseline() {
    if (!activeConnId || busy) return;
    busy = true;
    errMsg = '';
    try {
      const snap = await databaseApi.captureDBPlanDriftSnapshot(
        activeConnId,
        label.trim() || 'baseline',
        buildTrackedQueries() as unknown as Parameters<typeof databaseApi.captureDBPlanDriftSnapshot>[2],
        true,
      );
      baseline = snap;
      onLog?.('db', 'ok', `Saved ${snap.engine || activeEngine} plan drift baseline (${snap.objects.length} objects)`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function checkDrift() {
    if (!activeConnId || busy) return;
    busy = true;
    errMsg = '';
    try {
      const rep = await databaseApi.runDBPlanDriftCheck(
        activeConnId,
        buildTrackedQueries() as unknown as Parameters<typeof databaseApi.runDBPlanDriftCheck>[1],
      );
      alerts = [rep, ...alerts].slice(0, 30);
      onLog?.('db', rep.verdict === 'regression' ? 'warn' : 'info', `Plan drift: ${rep.summary}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function exportBaseline() {
    if (!activeConnId) return;
    errMsg = '';
    try {
      const path = await coreApi.pickSavePath('Export plan drift baseline', 'plan-drift-baseline.json');
      if (!path) return;
      const saved = await databaseApi.saveDBPlanDriftSnapshotFile(activeConnId, path);
      onLog?.('db', 'ok', `Exported plan drift baseline to ${saved}`);
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function importBaseline() {
    if (!activeConnId) return;
    errMsg = '';
    try {
      const path = await coreApi.pickFile('Import plan drift baseline', 'JSON snapshot', '*.json');
      if (!path) return;
      baseline = await databaseApi.loadDBPlanDriftSnapshotFile(activeConnId, path);
      onLog?.('db', 'ok', `Loaded plan drift baseline ${baseline.id}`);
    } catch (err) {
      errMsg = String(err);
    }
  }
</script>

<div class="drift-root">
  <div class="drift-controls">
    {#if !connId}
      <UiSelect
        compact
        ariaLabel="Database connection"
        items={supportedConns}
        value={selectedConnId}
        onValueChange={(v) => (selectedConnId = v)}
        className="drift-conn"
      />
    {/if}
    <input
      class="ui-input mono drift-sm"
      type="text"
      bind:value={label}
      placeholder="label"
      aria-label="Baseline label"
    />
    <input
      class="ui-input mono drift-sm"
      type="text"
      bind:value={queryName}
      placeholder="query name (opt)"
      aria-label="Tracked query name"
    />
    <input
      class="ui-input mono drift-sql"
      type="text"
      bind:value={querySql}
      placeholder="Optional SQL to track EXPLAIN plan"
      aria-label="Tracked query SQL"
    />
    <UiButton size="sm" variant="primary" disabled={busy || !activeConnId} onclick={() => void saveBaseline()}>
      Save Baseline
    </UiButton>
    <UiButton
      size="sm"
      variant="default"
      disabled={busy || !activeConnId || !baseline}
      onclick={() => void checkDrift()}
    >
      Check Drift
    </UiButton>
    <UiButton size="sm" variant="ghost" disabled={busy || !baseline} onclick={() => void exportBaseline()}>
      Export
    </UiButton>
    <UiButton size="sm" variant="ghost" disabled={busy || !activeConnId} onclick={() => void importBaseline()}>
      Import
    </UiButton>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  {#if baseline}
    <div class="drift-base mono muted">
      Baseline: <strong>{baseline.label || baseline.id}</strong> · hash {baseline.schemaHash} · {baseline.objects
        .length} objects · {baseline.queries?.length ?? 0} tracked queries · {baseline.capturedAt}
    </div>
  {:else if activeConnId}
    <div class="drift-base mono muted">No baseline saved for this {activeEngine} connection yet.</div>
  {/if}

  <div class="drift-list">
    {#if alerts.length === 0}
      <UiEmptyState
        centered
        icon="layers"
        title="No drift checks recorded"
        description="Save a schema/plan baseline (SQLite, PostgreSQL, MySQL, MariaDB, MSSQL), then run Check Drift to persist regression alerts."
      />
    {:else}
      {#each alerts as a, idx (`${a.candidateId}-${idx}`)}
        <div class="drift-item">
          <div class="drift-item-head">
            <span
              class={[
                'badge mono',
                {
                  err: Boolean(a.verdict === 'regression'),
                  warn: Boolean(a.verdict === 'drift'),
                  ok: Boolean(a.verdict === 'clean'),
                },
              ]}
            >
              {a.verdict}
            </span>
            <span class="drift-summary">{a.summary}</span>
            <span class="mono muted drift-ts">{a.comparedAt}</span>
          </div>
          {#if a.regressionAlerts?.length}
            <ul class="drift-alerts mono">
              {#each a.regressionAlerts as msg (msg)}
                <li>{msg}</li>
              {/each}
            </ul>
          {/if}
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .drift-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .drift-controls {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  :global(.drift-conn) {
    width: 160px;
  }
  .drift-sm {
    width: 120px;
    height: var(--input-h-sm);
  }
  .drift-sql {
    flex: 1;
    min-width: 180px;
    height: var(--input-h-sm);
  }
  .drift-base {
    padding: 5px 10px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .drift-list {
    flex: 1;
    overflow: auto;
    display: flex;
    flex-direction: column;
  }
  .drift-item {
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .drift-item-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .drift-summary {
    font-size: 0.8571rem;
    color: var(--text);
  }
  .drift-ts {
    font-size: 0.7143rem;
    margin-left: auto;
  }
  .drift-alerts {
    margin: 0;
    padding-left: 18px;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
</style>
