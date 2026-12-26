<script lang="ts">
  import { UiButton, UiEmptyState, UiSplitPane } from '../../components/ui';
  import { httpApi, type RequestTraceDetail, type RequestTraceSummary } from '../../modules/http/api';
  import RequestTraceDetailPane from './RequestTraceDetailPane.svelte';
  import { methodBadgeTone, statusTone } from './httpHelpers';

  interface Props {
    open: boolean;
    initialTraceId?: string;
    onClose: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { open, initialTraceId = '', onClose, onLog }: Props = $props();

  let enabled = $state(false);
  let loadingList = $state(false);
  let loadingDetail = $state(false);
  let busy = $state(false);
  let errMsg = $state('');
  let traces = $state.raw<RequestTraceSummary[]>([]);
  let pinnedIds = $state.raw<Set<string>>(new Set());
  let showPinned = $state(false);
  let selectedId = $state('');
  let detail = $state.raw<RequestTraceDetail | null>(null);
  let prevOpen = false;
  let lastInitId = '';
  let detailSeq = 0;

  $effect(() => {
    if (open && (!prevOpen || (initialTraceId && initialTraceId !== lastInitId))) {
      lastInitId = initialTraceId;
      void refresh(initialTraceId);
    }
    prevOpen = open;
  });

  function shortPath(raw: string): string {
    try {
      const u = new URL(raw);
      return `${u.pathname}${u.search}`;
    } catch {
      return raw;
    }
  }

  async function refresh(preferredId = '') {
    loadingList = true;
    errMsg = '';
    try {
      const [status, list, pinned] = await Promise.all([
        httpApi.getRequestTraceStatus(),
        showPinned ? httpApi.listPinnedRequestTraces(50) : httpApi.listRequestTraces(50),
        httpApi.listPinnedRequestTraces(50),
      ]);
      enabled = status.enabled;
      pinnedIds = new Set(pinned.map((p) => p.id));
      traces = list;
      const target =
        preferredId && list.some((t) => t.id === preferredId || t.exchangeId === preferredId)
          ? (list.find((t) => t.id === preferredId || t.exchangeId === preferredId)?.id ?? '')
          : selectedId && list.some((t) => t.id === selectedId)
            ? selectedId
            : (list[0]?.id ?? '');
      selectedId = target;
      if (target) {
        await loadDetail(target);
      } else {
        detail = null;
      }
    } catch (err) {
      errMsg = String(err);
    } finally {
      loadingList = false;
    }
  }

  async function loadDetail(traceId: string) {
    const seq = ++detailSeq;
    loadingDetail = true;
    errMsg = '';
    try {
      const res = await httpApi.getRequestTraceDetail(traceId);
      if (seq !== detailSeq) return;
      detail = res;
    } catch (err) {
      if (seq !== detailSeq) return;
      detail = null;
      errMsg = String(err);
    } finally {
      if (seq === detailSeq) loadingDetail = false;
    }
  }

  async function toggleEnabled() {
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      const next = !enabled;
      enabled = await httpApi.setRequestTraceEnabled(next);
      onLog?.('trace', 'info', enabled ? 'Request tracing enabled' : 'Request tracing paused');
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function clearAll() {
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.clearRequestTraces();
      traces = [];
      selectedId = '';
      detail = null;
      onLog?.('trace', 'ok', 'Cleared request traces');
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (open && e.key === 'Escape') {
      e.stopPropagation();
      onClose();
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
  <div class="tr-backdrop" role="presentation" onclick={onClose}>
    <div
      class="tr-drawer"
      role="dialog"
      aria-modal="true"
      aria-label="Request trace inspector"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={handleKeydown}
    >
      <header class="tr-head">
        <div class="tr-title-wrap">
          <strong class="tr-title">Request Traces</strong>
          <span class="mono muted tr-count">{traces.length}</span>
        </div>
        <div class="tr-actions">
          <UiButton
            size="sm"
            variant={showPinned ? 'default' : 'ghost'}
            ariaPressed={showPinned}
            disabled={busy}
            onclick={() => {
              showPinned = !showPinned;
              void refresh();
            }}
          >
            Pinned ({pinnedIds.size})
          </UiButton>
          <UiButton
            size="sm"
            variant={enabled ? 'default' : 'ghost'}
            ariaPressed={enabled}
            disabled={busy}
            onclick={() => void toggleEnabled()}
          >
            {enabled ? 'Recording' : 'Paused'}
          </UiButton>
          <UiButton
            size="sm"
            variant="icon"
            icon="refresh"
            title="Refresh traces"
            ariaLabel="Refresh traces"
            disabled={loadingList}
            onclick={() => void refresh()}
          />
          <UiButton
            size="sm"
            variant="ghost"
            icon="trash"
            disabled={busy || traces.length === 0}
            onclick={() => void clearAll()}
          >
            Clear
          </UiButton>
          <UiButton
            size="sm"
            variant="icon"
            icon="close"
            title="Close trace drawer"
            ariaLabel="Close trace drawer"
            onclick={onClose}
          />
        </div>
      </header>

      {#if errMsg}
        <div class="inline-banner err" role="alert">
          <span class="tr-err">{errMsg}</span>
          <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
        </div>
      {/if}

      <div class="tr-content">
        <UiSplitPane
          storageKey="requestTraceDrawerSplit"
          defaultSize={270}
          minFirst={200}
          maxFirst={420}
          minSecond={280}
          ariaLabel="Resize request trace list"
        >
          {#snippet first()}
            <div class="tr-list">
              {#if traces.length === 0 && !loadingList}
                <UiEmptyState
                  centered
                  icon="clock"
                  title="No traces yet"
                  description={enabled
                    ? 'Proxy traffic requests will correlate SQL, logs, and Mailpit messages here.'
                    : 'Enable recording to capture correlated request traces.'}
                />
              {:else}
                {#each traces as t (t.id)}
                  <button
                    type="button"
                    class="list-row tr-row"
                    class:sel-row={selectedId === t.id}
                    onclick={() => {
                      selectedId = t.id;
                      void loadDetail(t.id);
                    }}
                  >
                    <div class="tr-row-top">
                      <span class="mono tr-method tone-{methodBadgeTone(t.method)}">{t.method}</span>
                      <span class="mono tr-path truncate" title={t.url}>{shortPath(t.url)}</span>
                      <span class="mono tr-status tone-{statusTone(t.statusCode)}">{t.statusCode || 'ERR'}</span>
                    </div>
                    <div class="tr-row-sub mono muted">
                      <span>{t.durationMs} ms</span>
                      <span>SQL {t.sqlCount}</span>
                      <span>Log {t.logCount}</span>
                      <span>Mail {t.mailCount}</span>
                    </div>
                  </button>
                {/each}
              {/if}
            </div>
          {/snippet}

          {#snippet second()}
            {#if loadingDetail && !detail}
              <div class="tr-loading muted">Loading trace details…</div>
            {:else if detail}
              <RequestTraceDetailPane
                {detail}
                isPinned={pinnedIds.has(detail.summary.id)}
                onPinChange={() => void refresh(detail?.summary.id ?? '')}
                {onLog}
              />
            {:else}
              <UiEmptyState
                centered
                icon="file-text"
                title="Select a trace"
                description="Pick a captured request on the left to inspect correlated activity."
              />
            {/if}
          {/snippet}
        </UiSplitPane>
      </div>
    </div>
  </div>
{/if}

<style>
  .tr-backdrop {
    position: fixed;
    inset: 0;
    z-index: 60;
    background: color-mix(in srgb, var(--bg-deep) 70%, transparent);
    display: flex;
    justify-content: flex-end;
  }
  .tr-drawer {
    width: min(860px, 92vw);
    height: 100%;
    background: var(--bg);
    border-left: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .tr-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    flex: none;
    flex-wrap: wrap;
  }
  .tr-title-wrap {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .tr-title {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .tr-count {
    font-size: 0.7857rem;
  }
  .tr-actions {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .tr-content {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .tr-list {
    height: 100%;
    overflow-y: auto;
    background: var(--bg);
    border-right: 1px solid var(--border);
  }
  .tr-row {
    width: 100%;
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 3px;
    padding: 8px 10px;
    text-align: left;
    cursor: pointer;
    border-bottom: 1px solid var(--border);
  }
  .tr-row-top {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .tr-method {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 40px;
    flex: none;
  }
  .tr-path {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
  }
  .tr-status {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .tr-row-sub {
    display: flex;
    gap: 8px;
    font-size: 0.7143rem;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
  .tr-loading {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100%;
    font-size: 0.8571rem;
  }
  .tr-err {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
