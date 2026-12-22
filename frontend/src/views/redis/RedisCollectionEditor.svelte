<script lang="ts">
  import { UiButton } from '../../components/ui';
  import {
    redisApi,
    type RedisConnection,
    type RedisHashField,
    type RedisListItem,
    type RedisZSetMember,
  } from '../../modules/redis/api';
  import RedisCollectionTable from './RedisCollectionTable.svelte';
  import type { RedisCollectionType } from './redisHelpers';
  import { buildCollectionTableHandlers, loadRedisCollectionPage } from './redisOps';

  interface Props {
    conn: RedisConnection | null;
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
      return `${shown} on page, ${totalLength} total (cursor ${nextCursor})`;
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
    const seq = ++loadSeq;
    loading = true;
    errMsg = '';
    try {
      const page = await loadRedisCollectionPage(
        connId,
        targetKey,
        keyType,
        cursor,
        start,
        matchPattern.trim() || '*',
        PAGE_SIZE,
      );
      if (seq !== loadSeq || conn?.id !== connId || keyName !== targetKey) return;
      totalLength = page.totalLength;
      if (page.hashFields) hashFields = page.hashFields;
      if (page.setMembers) setMembers = page.setMembers;
      if (page.listItems) listItems = page.listItems;
      if (page.zsetMembers) zsetMembers = page.zsetMembers;
      if (page.nextCursor !== undefined) nextCursor = page.nextCursor;
      if (page.pageStart !== undefined) pageStart = page.pageStart;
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

  function mut(title: string, msg: string, btn: string, op: (cp: boolean) => Promise<unknown>, logMsg: string) {
    runWrite(title, msg, btn, async (cp) => {
      await op(cp);
      onLog('redis', 'ok', logMsg);
    });
  }

  const tableHandlers = buildCollectionTableHandlers(
    () => conn!.id,
    () => keyName,
    mut,
  );

  function handleAddSubmit() {
    if (!conn || addPrimary === '') return;
    const v = addPrimary;
    if (keyType === 'hash') {
      const val = addSecondary;
      mut(
        `Set hash field "${v}"?`,
        `Run HSET on "${keyName}" [${conn.env}]?`,
        'Set field',
        async (cp) => {
          await redisApi.redisHashSet(conn!.id, keyName, v, val, cp);
          addPrimary = '';
          addSecondary = '';
        },
        `HSET ${keyName} ${v}`,
      );
    } else if (keyType === 'list') {
      pushList(false);
    } else if (keyType === 'set') {
      mut(
        `Add member to "${keyName}"?`,
        `Run SADD on "${keyName}" [${conn.env}]?`,
        'Add member',
        async (cp) => {
          await redisApi.redisSetAdd(conn!.id, keyName, [v], cp);
          addPrimary = '';
        },
        `SADD ${keyName}`,
      );
    } else {
      const score = Number(addScore);
      if (!Number.isFinite(score)) return void (errMsg = 'Score must be a finite number.');
      mut(
        `Add ZSet member "${v}"?`,
        `Run ZADD (${score}) on "${keyName}" [${conn.env}]?`,
        'Add member',
        async (cp) => {
          await redisApi.redisZSetAdd(conn!.id, keyName, score, v, cp);
          addPrimary = '';
        },
        `ZADD ${keyName} ${score} ${v}`,
      );
    }
  }

  function pushList(left: boolean) {
    if (!conn || addPrimary === '') return;
    const val = addPrimary;
    const cmd = left ? 'LPUSH' : 'RPUSH';
    mut(
      `${cmd} to "${keyName}"?`,
      `Run ${cmd} on "${keyName}" [${conn.env}]?`,
      cmd,
      async (cp) => {
        await redisApi.redisListPush(conn!.id, keyName, [val], left, cp);
        addPrimary = '';
      },
      `${cmd} ${keyName}`,
    );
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
    {...tableHandlers}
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
    background: var(--bg);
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
