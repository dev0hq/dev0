<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import { redisApi, type RedisStreamRangeResult } from '../../modules/redis/api';
  import { copyText } from '../../lib/ui';
  import type { DBConnection } from '../../lib/types';
  import RedisStreamAddForm from './RedisStreamAddForm.svelte';
  import RedisStreamGroupsPane from './RedisStreamGroupsPane.svelte';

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

  const SUB_TABS: UiTabItem[] = [
    { id: 'entries', label: 'Entries' },
    { id: 'groups', label: 'Consumer Groups' },
  ];

  let subTab = $state<'entries' | 'groups'>('entries');
  let streamKey = $state('');
  let reverseOrder = $state(true);
  let rangeStart = $state('+');
  let rangeEnd = $state('-');
  let rangeCount = $state(50);
  let result = $state.raw<RedisStreamRangeResult | null>(null);
  let loading = $state(false);
  let errMsg = $state('');

  let trimOpen = $state(false);
  let trimMaxLen = $state(1000);
  let trimApprox = $state(true);
  let trimming = $state(false);

  let addOpen = $state(false);
  let adding = $state(false);

  let loadSeq = 0;
  let lastConnId = '';
  let lastInitialKey = '';

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      loadSeq++;
      loading = adding = trimming = false;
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

  function toggleOrder() {
    reverseOrder = !reverseOrder;
    if (reverseOrder && rangeStart === '-' && rangeEnd === '+') {
      rangeStart = '+';
      rangeEnd = '-';
    } else if (!reverseOrder && rangeStart === '+' && rangeEnd === '-') {
      rangeStart = '-';
      rangeEnd = '+';
    }
    if (conn && streamKey.trim()) void loadStream();
  }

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
      const res = reverseOrder
        ? await redisApi.redisStreamRevRange(connId, key, rangeStart.trim() || '+', rangeEnd.trim() || '-', count)
        : await redisApi.redisStreamRange(connId, key, rangeStart.trim() || '-', rangeEnd.trim() || '+', count);
      if (seq !== loadSeq || conn?.id !== connId) return;
      result = res;
    } catch (err) {
      if (seq !== loadSeq || conn?.id !== connId) return;
      errMsg = String(err);
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  function requestTrimStream() {
    if (!conn || conn.readOnly || !streamKey.trim() || trimming) return;
    const maxLen = Math.max(0, Math.floor(Number(trimMaxLen) || 0));
    const connId = conn.id;
    const key = streamKey.trim();
    const approx = trimApprox;
    onGuardMutation(
      `Trim stream "${key}"?`,
      `Run XTRIM "${key}" MAXLEN ${approx ? '~ ' : ''}${maxLen} on "${conn.label}" [${conn.env}]?`,
      'Trim stream',
      async (confirmProd) => {
        trimming = true;
        errMsg = '';
        try {
          const removed = await redisApi.redisStreamTrim(connId, key, maxLen, approx, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XTRIM ${key} -> removed ${removed} entries`);
          trimOpen = false;
          await loadStream();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          trimming = false;
        }
      },
    );
  }

  function requestAddEntry(rawId: string, rawFieldsText: string) {
    if (!conn || conn.readOnly || !streamKey.trim() || adding) return;
    let fields: Record<string, string>;
    try {
      fields = parseFieldsInput(rawFieldsText);
    } catch (err) {
      errMsg = String(err);
      return;
    }
    const connId = conn.id;
    const key = streamKey.trim();
    const id = rawId.trim() || '*';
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
      if (subTab === 'entries') void loadStream();
    }}
  >
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Stream view mode"
      items={SUB_TABS}
      value={subTab}
      onValueChange={(v) => (subTab = v as 'entries' | 'groups')}
    />
    <input
      class="ui-input mono key-in"
      aria-label="Stream key"
      placeholder="Stream key (e.g. events:orders)"
      bind:value={streamKey}
    />
    {#if subTab === 'entries'}
      <input
        class="ui-input mono bound-in"
        aria-label="Range start"
        placeholder={reverseOrder ? '+' : '-'}
        bind:value={rangeStart}
      />
      <input
        class="ui-input mono bound-in"
        aria-label="Range end"
        placeholder={reverseOrder ? '-' : '+'}
        bind:value={rangeEnd}
      />
      <input
        class="ui-input mono count-in"
        type="number"
        min="1"
        max="500"
        aria-label="Range count"
        bind:value={rangeCount}
      />
      <UiButton
        size="sm"
        variant="ghost"
        title="Toggle newest-first (XREVRANGE) vs oldest-first (XRANGE)"
        onclick={toggleOrder}
      >
        {reverseOrder ? 'Newest' : 'Oldest'}
      </UiButton>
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
      {#if conn && !conn.readOnly}
        <UiButton size="sm" variant="ghost" ariaPressed={trimOpen} onclick={() => (trimOpen = !trimOpen)}>
          Trim
        </UiButton>
        <UiButton size="sm" variant="ghost" icon="plus" ariaPressed={addOpen} onclick={() => (addOpen = !addOpen)}>
          XADD
        </UiButton>
      {/if}
    {/if}
  </form>

  {#if subTab === 'entries' && result}
    <div class="meta-strip">
      <UiMetaRow
        mono
        items={[`XLEN ${result.length}`, `${result.entries.length} shown`, reverseOrder ? 'XREVRANGE' : 'XRANGE']}
      />
    </div>
  {/if}

  {#if subTab === 'entries' && trimOpen && conn && !conn.readOnly}
    <form
      class="trim-bar"
      onsubmit={(e) => {
        e.preventDefault();
        requestTrimStream();
      }}
    >
      <span class="mono muted trim-lbl">XTRIM MAXLEN</span>
      <label class="approx-chk">
        <input type="checkbox" bind:checked={trimApprox} />
        <span class="mono">~</span>
      </label>
      <input
        class="ui-input mono count-in"
        type="number"
        min="0"
        aria-label="Trim max length"
        bind:value={trimMaxLen}
      />
      <UiButton size="sm" type="submit" disabled={!streamKey.trim() || trimming} loading={trimming}>
        Apply trim
      </UiButton>
      <UiButton size="sm" variant="ghost" onclick={() => (trimOpen = false)}>Cancel</UiButton>
    </form>
  {/if}

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss stream error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  {#if subTab === 'groups'}
    <RedisStreamGroupsPane {conn} {streamKey} {onLog} {onGuardMutation} />
  {:else}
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
          description="Enter a stream key and click Load to run XREVRANGE or XRANGE."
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

    {#if addOpen && conn && !conn.readOnly}
      <RedisStreamAddForm {streamKey} {adding} onSubmit={(id, text) => requestAddEntry(id, text)} />
    {/if}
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
  .tool-bar,
  .trim-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .meta-strip {
    padding: 4px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .key-in {
    flex: 1;
    min-width: 140px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .bound-in,
  .count-in {
    width: 66px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .trim-lbl,
  .approx-chk {
    font-size: 0.7857rem;
    display: inline-flex;
    align-items: center;
    gap: 4px;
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
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
  }
  .entry-row {
    border-bottom: 1px solid var(--border);
    padding: 8px 2px;
  }
  .entry-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 4px;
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
</style>
