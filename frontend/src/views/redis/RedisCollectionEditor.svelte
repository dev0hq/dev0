<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { redisApi, type RedisHashField, type RedisListItem, type RedisZSetMember } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';
  import RedisCollectionTable from './RedisCollectionTable.svelte';
  import type { RedisCollectionType } from './redisHelpers';

  interface Props {
    conn: DBConnection | null;
    keyName: string;
    keyType: RedisCollectionType;
    onCopy: (text: string, msg: string) => void;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  const PAGE_SIZE = 50;

  let { conn, keyName, keyType, onCopy, onLog, onGuardMutation }: Props = $props();

  let loading = $state(false);
  let mutating = $state(false);
  let errMsg = $state('');
  let totalLength = $state(0);

  // Hash / Set cursor pagination
  let matchPattern = $state('*');
  let cursorHistory = $state<number[]>([0]);
  let nextCursor = $state(0);

  // List / ZSet range pagination
  let pageStart = $state(0);

  // Loaded page rows
  let hashFields = $state.raw<RedisHashField[]>([]);
  let listItems = $state.raw<RedisListItem[]>([]);
  let setMembers = $state.raw<string[]>([]);
  let zsetMembers = $state.raw<RedisZSetMember[]>([]);

  // Add form fields
  let addPrimary = $state('');
  let addSecondary = $state('');
  let addScore = $state('0');

  let loadSeq = 0;
  let lastScope = '';

  const canWrite = $derived(Boolean(conn && !conn.readOnly));
  const currentCursor = $derived(cursorHistory[cursorHistory.length - 1] ?? 0);
  const hasPrevPage = $derived(keyType === 'hash' || keyType === 'set' ? cursorHistory.length > 1 : pageStart > 0);
  const hasNextPage = $derived(
    keyType === 'hash' || keyType === 'set' ? nextCursor !== 0 : pageStart + PAGE_SIZE < totalLength,
  );
  const pageSummary = $derived.by(() => {
    if (keyType === 'hash' || keyType === 'set') {
      const shown = keyType === 'hash' ? hashFields.length : setMembers.length;
      return `${shown} on page · ${totalLength} total · cursor ${nextCursor}`;
    }
    const shown = keyType === 'list' ? listItems.length : zsetMembers.length;
    if (totalLength === 0) return '0 items';
    const endIdx = Math.max(pageStart, pageStart + shown - 1);
    return `${pageStart}–${endIdx} of ${totalLength}`;
  });

  $effect(() => {
    const scope = `${conn?.id ?? ''}|${keyType}|${keyName}`;
    if (scope !== lastScope) {
      lastScope = scope;
      matchPattern = '*';
      cursorHistory = [0];
      nextCursor = 0;
      pageStart = 0;
      addPrimary = '';
      addSecondary = '';
      addScore = '0';
      errMsg = '';
      void loadPage(0, 0);
    }
  });

  async function loadPage(cursor = currentCursor, start = pageStart) {
    if (!conn || !keyName) return;
    const connId = conn.id;
    const targetKey = keyName;
    const targetType = keyType;
    const seq = ++loadSeq;
    loading = true;
    errMsg = '';
    try {
      if (targetType === 'hash') {
        const res = await redisApi.redisHashScan(connId, targetKey, cursor, matchPattern.trim() || '*', PAGE_SIZE);
        if (seq !== loadSeq || conn?.id !== connId || keyName !== targetKey) return;
        hashFields = res.fields;
        totalLength = res.length;
        nextCursor = res.cursor;
      } else if (targetType === 'set') {
        const res = await redisApi.redisSetScan(connId, targetKey, cursor, matchPattern.trim() || '*', PAGE_SIZE);
        if (seq !== loadSeq || conn?.id !== connId || keyName !== targetKey) return;
        setMembers = res.members;
        totalLength = res.length;
        nextCursor = res.cursor;
      } else if (targetType === 'list') {
        const res = await redisApi.redisListRange(connId, targetKey, start, start + PAGE_SIZE - 1);
        if (seq !== loadSeq || conn?.id !== connId || keyName !== targetKey) return;
        listItems = res.items;
        totalLength = res.length;
        pageStart = res.start;
      } else {
        const res = await redisApi.redisZSetRange(connId, targetKey, start, start + PAGE_SIZE - 1);
        if (seq !== loadSeq || conn?.id !== connId || keyName !== targetKey) return;
        zsetMembers = res.members;
        totalLength = res.length;
        pageStart = res.start;
      }
    } catch (err) {
      if (seq === loadSeq && conn?.id === connId) errMsg = String(err);
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  function applyFilter() {
    cursorHistory = [0];
    nextCursor = 0;
    void loadPage(0, 0);
  }

  function goPrev() {
    if (keyType === 'hash' || keyType === 'set') {
      if (cursorHistory.length <= 1) return;
      const prev = cursorHistory.slice(0, -1);
      cursorHistory = prev;
      void loadPage(prev[prev.length - 1], 0);
    } else {
      const prevStart = Math.max(0, pageStart - PAGE_SIZE);
      pageStart = prevStart;
      void loadPage(0, prevStart);
    }
  }

  function goNext() {
    if (keyType === 'hash' || keyType === 'set') {
      if (nextCursor === 0) return;
      const target = nextCursor;
      cursorHistory = [...cursorHistory, target];
      void loadPage(target, 0);
    } else if (pageStart + PAGE_SIZE < totalLength) {
      const nextStart = pageStart + PAGE_SIZE;
      pageStart = nextStart;
      void loadPage(0, nextStart);
    }
  }

  function runWrite(title: string, message: string, confirmLabel: string, op: (confirmProd: boolean) => Promise<void>) {
    if (!conn || conn.readOnly || mutating) return;
    const connId = conn.id;
    onGuardMutation(title, message, confirmLabel, async (confirmProd) => {
      mutating = true;
      errMsg = '';
      try {
        await op(confirmProd);
        if (conn?.id === connId) await loadPage(currentCursor, pageStart);
      } catch (err) {
        if (conn?.id === connId) errMsg = String(err);
      } finally {
        mutating = false;
      }
    });
  }

  function handleAddSubmit() {
    if (!conn) return;
    if (keyType === 'hash' && addPrimary) {
      const f = addPrimary;
      const v = addSecondary;
      runWrite(`Set hash field "${f}"?`, `Run HSET on "${keyName}" [${conn.env}]?`, 'Set field', async (cp) => {
        await redisApi.redisHashSet(conn!.id, keyName, f, v, cp);
        addPrimary = '';
        addSecondary = '';
        onLog('redis', 'ok', `HSET ${keyName} ${f}`);
      });
    } else if (keyType === 'list' && addPrimary !== '') {
      pushList(false);
    } else if (keyType === 'set' && addPrimary !== '') {
      const m = addPrimary;
      runWrite(`Add member to "${keyName}"?`, `Run SADD on "${keyName}" [${conn.env}]?`, 'Add member', async (cp) => {
        await redisApi.redisSetAdd(conn!.id, keyName, [m], cp);
        addPrimary = '';
        onLog('redis', 'ok', `SADD ${keyName}`);
      });
    } else if (keyType === 'zset' && addPrimary !== '') {
      const score = Number(addScore);
      if (!Number.isFinite(score)) return void (errMsg = 'Score must be a finite number.');
      const m = addPrimary;
      runWrite(
        `Add ZSet member "${m}"?`,
        `Run ZADD (${score}) on "${keyName}" [${conn.env}]?`,
        'Add member',
        async (cp) => {
          await redisApi.redisZSetAdd(conn!.id, keyName, score, m, cp);
          addPrimary = '';
          onLog('redis', 'ok', `ZADD ${keyName} ${score} ${m}`);
        },
      );
    }
  }

  function pushList(left: boolean) {
    if (!conn || addPrimary === '') return;
    const val = addPrimary;
    const cmd = left ? 'LPUSH' : 'RPUSH';
    runWrite(`${cmd} to "${keyName}"?`, `Run ${cmd} on "${keyName}" [${conn.env}]?`, cmd, async (cp) => {
      await redisApi.redisListPush(conn!.id, keyName, [val], left, cp);
      addPrimary = '';
      onLog('redis', 'ok', `${cmd} ${keyName}`);
    });
  }
</script>

<div class="col-editor">
  <div class="col-bar">
    {#if keyType === 'hash' || keyType === 'set'}
      <form
        class="inline-form"
        onsubmit={(e) => {
          e.preventDefault();
          applyFilter();
        }}
      >
        <input
          class="ui-input mono bar-in filter-in"
          aria-label="Filter pattern"
          placeholder="MATCH *"
          bind:value={matchPattern}
        />
        <UiButton size="sm" type="submit" disabled={loading}>Filter</UiButton>
      </form>
    {/if}
    <span class="mono muted bar-meta">{pageSummary}</span>
    <div class="bar-pager">
      <UiButton size="sm" disabled={loading || !hasPrevPage} onclick={goPrev}>Prev</UiButton>
      <UiButton size="sm" disabled={loading || !hasNextPage} onclick={goNext}>Next</UiButton>
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        title="Reload page"
        ariaLabel="Reload collection page"
        disabled={loading}
        onclick={() => void loadPage(currentCursor, pageStart)}
      />
    </div>
  </div>

  {#if canWrite}
    <form
      class="col-add-bar"
      onsubmit={(e) => {
        e.preventDefault();
        handleAddSubmit();
      }}
    >
      {#if keyType === 'hash'}
        <input
          class="ui-input mono bar-in add-field"
          aria-label="New hash field"
          placeholder="Field"
          bind:value={addPrimary}
        />
        <input
          class="ui-input mono bar-in flex-1"
          aria-label="New hash value"
          placeholder="Value"
          bind:value={addSecondary}
        />
        <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || !addPrimary}>
          HSET
        </UiButton>
      {:else if keyType === 'list'}
        <input
          class="ui-input mono bar-in flex-1"
          aria-label="New list value"
          placeholder="Element value"
          bind:value={addPrimary}
        />
        <UiButton size="sm" disabled={mutating || addPrimary === ''} onclick={() => pushList(true)}>LPUSH</UiButton>
        <UiButton size="sm" variant="primary" type="submit" disabled={mutating || addPrimary === ''}>RPUSH</UiButton>
      {:else if keyType === 'set'}
        <input
          class="ui-input mono bar-in flex-1"
          aria-label="New set member"
          placeholder="Member value"
          bind:value={addPrimary}
        />
        <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || addPrimary === ''}>
          SADD
        </UiButton>
      {:else}
        <input
          class="ui-input mono bar-in add-score"
          type="number"
          step="any"
          aria-label="Sorted set score"
          placeholder="Score"
          bind:value={addScore}
        />
        <input
          class="ui-input mono bar-in flex-1"
          aria-label="New sorted set member"
          placeholder="Member"
          bind:value={addPrimary}
        />
        <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || addPrimary === ''}>
          ZADD
        </UiButton>
      {/if}
    </form>
  {/if}

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-msg">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <RedisCollectionTable
    {keyType}
    {canWrite}
    {loading}
    {mutating}
    {hashFields}
    {listItems}
    {setMembers}
    {zsetMembers}
    {onCopy}
    onUpdateHash={(field, value) =>
      runWrite(`Update hash field "${field}"?`, `Overwrite "${field}" in "${keyName}"?`, 'Update field', async (cp) => {
        await redisApi.redisHashSet(conn!.id, keyName, field, value, cp);
        onLog('redis', 'ok', `Updated ${keyName}.${field}`);
      })}
    onDeleteHash={(field) =>
      runWrite(`Delete hash field "${field}"?`, `Remove "${field}" from "${keyName}"?`, 'Delete field', async (cp) => {
        await redisApi.redisHashDel(conn!.id, keyName, [field], cp);
        onLog('redis', 'ok', `HDEL ${keyName} ${field}`);
      })}
    onUpdateList={(index, value) =>
      runWrite(
        `Update list index ${index}?`,
        `Run LSET at index ${index} in "${keyName}"?`,
        'Update item',
        async (cp) => {
          await redisApi.redisListSet(conn!.id, keyName, index, value, cp);
          onLog('redis', 'ok', `LSET ${keyName}[${index}]`);
        },
      )}
    onDeleteList={(value) =>
      runWrite(`Remove item from "${keyName}"?`, `Run LREM 1 on "${keyName}"?`, 'Remove item', async (cp) => {
        await redisApi.redisListRem(conn!.id, keyName, 1, value, cp);
        onLog('redis', 'ok', `LREM ${keyName}`);
      })}
    onDeleteSet={(member) =>
      runWrite(`Remove set member?`, `Run SREM "${member}" on "${keyName}"?`, 'Remove member', async (cp) => {
        await redisApi.redisSetRem(conn!.id, keyName, [member], cp);
        onLog('redis', 'ok', `SREM ${keyName}`);
      })}
    onUpdateZSet={(member, score) =>
      runWrite(
        `Update score for "${member}"?`,
        `Set score to ${score} in "${keyName}"?`,
        'Update score',
        async (cp) => {
          await redisApi.redisZSetAdd(conn!.id, keyName, score, member, cp);
          onLog('redis', 'ok', `ZADD ${keyName} ${score} ${member}`);
        },
      )}
    onDeleteZSet={(member) =>
      runWrite(
        `Remove ZSet member "${member}"?`,
        `Run ZREM "${member}" on "${keyName}"?`,
        'Remove member',
        async (cp) => {
          await redisApi.redisZSetRem(conn!.id, keyName, [member], cp);
          onLog('redis', 'ok', `ZREM ${keyName} ${member}`);
        },
      )}
  />
</div>

<style>
  .col-editor {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .col-bar,
  .col-add-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
    flex-wrap: wrap;
  }
  .col-add-bar {
    background: var(--surface);
  }
  .inline-form {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .bar-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .filter-in {
    width: 140px;
  }
  .add-field {
    width: 160px;
  }
  .add-score {
    width: 96px;
  }
  .bar-meta {
    font-size: 0.7857rem;
  }
  .bar-pager {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-left: auto;
  }
  .err-msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
