<script lang="ts">
  import { UiButton, UiEmptyState, UiFormField } from '../../components/ui';
  import { redisApi, type RedisStreamRangeResult } from '../../modules/redis/api';
  import { copyText } from '../../lib/ui';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    conn: DBConnection | null;
    initialKey?: string;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  let { conn, initialKey = '', onLog, onGuardMutation }: Props = $props();

  let streamKey = $state('');
  let rangeStart = $state('-');
  let rangeEnd = $state('+');
  let rangeCount = $state(50);
  let result = $state.raw<RedisStreamRangeResult | null>(null);
  let loading = $state(false);
  let errMsg = $state('');

  let addId = $state('*');
  let addFieldsText = $state('{"event":"ping"}');
  let adding = $state(false);

  let loadSeq = 0;
  let lastConnId = '';
  let lastInitialKey = '';

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      loadSeq++;
      loading = false;
      adding = false;
      result = null;
      errMsg = '';
    }
  });

  $effect(() => {
    if (initialKey && initialKey !== lastInitialKey) {
      lastInitialKey = initialKey;
      streamKey = initialKey;
    }
  });

  function parseFieldsInput(raw: string): Record<string, string> {
    const trimmed = raw.trim();
    if (!trimmed) throw new Error('Enter at least one field (JSON object or field=value lines).');
    if (trimmed.startsWith('{')) {
      const parsed = JSON.parse(trimmed) as unknown;
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        throw new Error('JSON fields must be a flat object.');
      }
      const out: Record<string, string> = {};
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        if (!k.trim()) throw new Error('Field name cannot be empty.');
        out[k] = typeof v === 'string' ? v : JSON.stringify(v);
      }
      if (Object.keys(out).length === 0) throw new Error('At least one field is required.');
      return out;
    }
    const out: Record<string, string> = {};
    for (const line of trimmed.split(/\r?\n/)) {
      const t = line.trim();
      if (!t) continue;
      const idx = t.indexOf('=');
      if (idx <= 0) throw new Error(`Invalid field line "${t}" (use field=value or JSON).`);
      out[t.slice(0, idx).trim()] = t.slice(idx + 1).trim();
    }
    if (Object.keys(out).length === 0) throw new Error('At least one field is required.');
    return out;
  }

  async function loadStream() {
    if (!conn || !streamKey.trim()) return;
    const connId = conn.id;
    const key = streamKey.trim();
    const count = Math.max(1, Math.min(500, Number(rangeCount) || 50));
    const seq = ++loadSeq;
    loading = true;
    errMsg = '';
    try {
      const res = await redisApi.redisStreamRange(connId, key, rangeStart.trim() || '-', rangeEnd.trim() || '+', count);
      if (seq !== loadSeq || conn?.id !== connId) return;
      result = res;
    } catch (err) {
      if (seq !== loadSeq || conn?.id !== connId) return;
      errMsg = String(err);
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  function requestAddEntry() {
    if (!conn || conn.readOnly || !streamKey.trim() || adding) return;
    let fields: Record<string, string>;
    try {
      fields = parseFieldsInput(addFieldsText);
    } catch (err) {
      errMsg = String(err);
      return;
    }
    const connId = conn.id;
    const key = streamKey.trim();
    const id = addId.trim() || '*';
    onGuardMutation(
      `Append to stream "${key}"?`,
      `Run XADD on "${key}" (id ${id}) on "${conn.label}" [${conn.env}]?`,
      'Append entry',
      async (confirmProd) => {
        adding = true;
        errMsg = '';
        try {
          const entryId = await redisApi.redisStreamAdd(connId, key, id, fields, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XADD ${key} -> ${entryId}`);
          await loadStream();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          adding = false;
        }
      },
    );
  }

  function requestDeleteEntry(entryId: string) {
    if (!conn || conn.readOnly || !streamKey.trim()) return;
    const connId = conn.id;
    const key = streamKey.trim();
    onGuardMutation(
      `Delete stream entry "${entryId}"?`,
      `Run XDEL on "${key}" for ID "${entryId}" on "${conn.label}" [${conn.env}]?`,
      'Delete entry',
      async (confirmProd) => {
        errMsg = '';
        try {
          await redisApi.redisStreamDel(connId, key, [entryId], confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XDEL ${key} ${entryId}`);
          await loadStream();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        }
      },
    );
  }
</script>

<div class="tool-pane">
  <form
    class="tool-bar"
    onsubmit={(e) => {
      e.preventDefault();
      void loadStream();
    }}
  >
    <input
      class="ui-input mono key-in"
      aria-label="Stream key"
      placeholder="Stream key (e.g. events:orders)"
      bind:value={streamKey}
    />
    <input class="ui-input mono bound-in" aria-label="XRANGE start" placeholder="-" bind:value={rangeStart} />
    <input class="ui-input mono bound-in" aria-label="XRANGE end" placeholder="+" bind:value={rangeEnd} />
    <input
      class="ui-input mono count-in"
      type="number"
      min="1"
      max="500"
      aria-label="XRANGE count"
      bind:value={rangeCount}
    />
    <UiButton
      variant="primary"
      size="sm"
      type="submit"
      icon="refresh"
      disabled={!conn || !streamKey.trim() || loading}
      {loading}
    >
      Load
    </UiButton>
    {#if result}
      <span class="mono muted meta-tag">XLEN {result.length} · {result.entries.length} shown</span>
    {/if}
  </form>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss stream error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="stream-list">
    {#if !conn}
      <UiEmptyState
        centered
        icon="layers"
        title="No connection"
        description="Select a Redis connection to inspect streams."
      />
    {:else if !result}
      <UiEmptyState
        centered
        icon="layers"
        title="Inspect a Redis Stream"
        description="Enter a stream key and click Load to run XRANGE."
      />
    {:else if result.entries.length === 0}
      <UiEmptyState
        centered
        icon="layers"
        title="No entries returned"
        description={`Stream "${result.key}" has ${result.length} entries in total.`}
      />
    {:else}
      {#each result.entries as entry (entry.id)}
        <div class="entry-row">
          <div class="entry-head">
            <span class="mono entry-id">{entry.id}</span>
            <div class="entry-actions">
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                title="Copy entry JSON"
                ariaLabel={`Copy stream entry ${entry.id}`}
                onclick={() => void copyText(JSON.stringify(entry, null, 2))}
              />
              {#if !conn.readOnly}
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title="Delete entry (XDEL)"
                  ariaLabel={`Delete stream entry ${entry.id}`}
                  onclick={() => requestDeleteEntry(entry.id)}
                />
              {/if}
            </div>
          </div>
          <pre class="entry-json">{JSON.stringify(entry.values, null, 2)}</pre>
        </div>
      {/each}
    {/if}
  </div>

  {#if conn && !conn.readOnly}
    <form
      class="add-box"
      onsubmit={(e) => {
        e.preventDefault();
        requestAddEntry();
      }}
    >
      <div class="add-row">
        <UiFormField label="Entry ID" forId="redis-xadd-id">
          <input id="redis-xadd-id" class="ui-input mono id-in" placeholder="*" bind:value={addId} />
        </UiFormField>
        <div class="flex-1 min-w-0">
          <UiFormField label="Fields (JSON object or field=value lines)" forId="redis-xadd-fields">
            <textarea
              id="redis-xadd-fields"
              class="ui-textarea mono fields-ta"
              rows="2"
              placeholder={'{"user":"ada","action":"login"}'}
              bind:value={addFieldsText}></textarea>
          </UiFormField>
        </div>
        <UiButton
          variant="primary"
          size="sm"
          type="submit"
          icon="plus"
          disabled={!streamKey.trim() || adding}
          loading={adding}
        >
          XADD
        </UiButton>
      </div>
    </form>
  {/if}
</div>

<style>
  .tool-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
  }
  .tool-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .key-in {
    flex: 1;
    min-width: 160px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .bound-in {
    width: 72px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .count-in {
    width: 68px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .meta-tag {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .stream-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .entry-row {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 8px 10px;
  }
  .entry-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 6px;
  }
  .entry-id {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--accent);
  }
  .entry-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .entry-json {
    margin: 0;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.45;
    color: var(--term-text);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .add-box {
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    padding: 8px 12px;
    flex: none;
  }
  .add-row {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }
  .id-in {
    width: 110px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .fields-ta {
    width: 100%;
    font-size: 0.8571rem;
    resize: vertical;
  }
</style>
