<script lang="ts">
  import { UiButton, UiTabs, type UiTabItem } from '../../components/ui';
  import { redisApi, type RedisConnection, type RedisStreamRangeResult } from '../../modules/redis/api';
  import { parseStreamFieldsInput } from './redisHelpers';
  import RedisStreamEntriesPane from './RedisStreamEntriesPane.svelte';
  import RedisStreamGroupsPane from './RedisStreamGroupsPane.svelte';

  interface Props {
    conn: RedisConnection | null;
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
    if (reverseOrder && rangeStart === '-' && rangeEnd === '+') [rangeStart, rangeEnd] = ['+', '-'];
    else if (!reverseOrder && rangeStart === '+' && rangeEnd === '-') [rangeStart, rangeEnd] = ['-', '+'];
    if (conn && streamKey.trim()) void loadStream();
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
      fields = parseStreamFieldsInput(rawFieldsText);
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

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss stream error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  {#if subTab === 'groups'}
    <RedisStreamGroupsPane {conn} {streamKey} {onLog} {onGuardMutation} />
  {:else}
    <RedisStreamEntriesPane
      {conn}
      {streamKey}
      {result}
      {reverseOrder}
      {trimOpen}
      bind:trimMaxLen
      bind:trimApprox
      {trimming}
      {addOpen}
      {adding}
      onTrimSubmit={requestTrimStream}
      onTrimCancel={() => (trimOpen = false)}
      onDeleteEntry={requestDeleteEntry}
      onAddEntry={requestAddEntry}
    />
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
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
