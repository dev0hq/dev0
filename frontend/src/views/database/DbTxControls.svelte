<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { databaseApi, type DBTxOptions, type DBTxStatus } from '../../modules/database/api';

  interface Props {
    hasActive: boolean;
    isReadOnly: boolean;
    connId?: string;
    txStatus?: DBTxStatus | null;
    txBusy?: boolean;
    onBeginTx?: () => void;
    onBeginTxWithOptions?: (opts: DBTxOptions) => void;
    onCommitTx?: () => void;
    onRollbackTx?: () => void;
    onTxStatusChange?: (st: DBTxStatus | null) => void;
  }

  const ISO_ITEMS: UiSelectItem[] = [
    { value: 'default', label: 'Default' },
    { value: 'read_uncommitted', label: 'Read Uncomm.' },
    { value: 'read_committed', label: 'Read Comm.' },
    { value: 'repeatable_read', label: 'Repeatable' },
    { value: 'serializable', label: 'Serializable' },
  ];

  let {
    hasActive,
    isReadOnly,
    connId = '',
    txStatus = null,
    txBusy = false,
    onBeginTx,
    onBeginTxWithOptions,
    onCommitTx,
    onRollbackTx,
    onTxStatusChange,
  }: Props = $props();

  let isolation = $state('default');
  let readOnlyTx = $state(false);
  let spName = $state('');
  let localTx = $state.raw<DBTxStatus | null>(null);
  let localBusy = $state(false);
  let txErr = $state('');
  let spSeq = 0;

  $effect(() => {
    localTx = txStatus;
  });

  const effectiveTx = $derived(localTx ?? txStatus);
  const busy = $derived(txBusy || localBusy);
  const savepoints = $derived(effectiveTx?.savepoints ?? []);
  const topSp = $derived(savepoints.length > 0 ? savepoints[savepoints.length - 1] : '');
  const effectiveRO = $derived(isReadOnly || readOnlyTx);
  const canStartTx = $derived(Boolean(hasActive && (onBeginTx || onBeginTxWithOptions || connId)));

  async function handleBegin() {
    if (!canStartTx || busy) return;
    txErr = '';
    const opts: DBTxOptions = { isolation, readOnly: effectiveRO };
    if (onBeginTxWithOptions) {
      onBeginTxWithOptions(opts);
      return;
    }
    if (connId) {
      localBusy = true;
      try {
        const st = await databaseApi.beginDBTxWithOptions(connId, opts);
        localTx = st;
        onTxStatusChange?.(st);
      } catch (err) {
        txErr = String(err);
      } finally {
        localBusy = false;
      }
      return;
    }
    if (!effectiveRO && onBeginTx) onBeginTx();
  }

  async function handleSavepoint() {
    const cid = effectiveTx?.connId || connId;
    if (!cid || busy) return;
    const raw = spName.trim() || `sp_${++spSeq}`;
    localBusy = true;
    txErr = '';
    try {
      const st = await databaseApi.savepointDBTx(cid, raw);
      localTx = st;
      spName = '';
      onTxStatusChange?.(st);
    } catch (err) {
      txErr = String(err);
    } finally {
      localBusy = false;
    }
  }

  async function handleReleaseSp() {
    const cid = effectiveTx?.connId || connId;
    if (!cid || !topSp || busy) return;
    localBusy = true;
    txErr = '';
    try {
      const st = await databaseApi.releaseDBSavepoint(cid, topSp);
      localTx = st;
      onTxStatusChange?.(st);
    } catch (err) {
      txErr = String(err);
    } finally {
      localBusy = false;
    }
  }

  async function handleRollbackSp() {
    const cid = effectiveTx?.connId || connId;
    if (!cid || !topSp || busy) return;
    localBusy = true;
    txErr = '';
    try {
      const st = await databaseApi.rollbackDBToSavepoint(cid, topSp);
      localTx = st;
      onTxStatusChange?.(st);
    } catch (err) {
      txErr = String(err);
    } finally {
      localBusy = false;
    }
  }
</script>

{#if hasActive && (onBeginTx || onBeginTxWithOptions || connId || effectiveTx?.active)}
  {#if effectiveTx?.active}
    <div class="tx-group" role="group" aria-label="Active session transaction controls">
      <span
        class="badge warn mono"
        title={`Isolation: ${effectiveTx.isolation ?? 'default'}${effectiveTx.readOnly ? ' (read-only)' : ''}`}
      >
        TX ({effectiveTx.statementCount ?? 0}){effectiveTx.readOnly ? ' RO' : ''}
      </span>
      <input
        class="ui-input mono sp-in"
        type="text"
        placeholder="sp_name"
        aria-label="Savepoint name"
        bind:value={spName}
        disabled={busy}
        onkeydown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            void handleSavepoint();
          }
        }}
      />
      <UiButton
        size="sm"
        variant="ghost"
        disabled={busy}
        title="Create savepoint"
        onclick={() => void handleSavepoint()}
      >
        + SP
      </UiButton>
      {#if savepoints.length > 0}
        <span class="badge mono sp-badge" title={`Savepoint stack: ${savepoints.join(' → ')}`}>
          {topSp}{savepoints.length > 1 ? ` (${savepoints.length})` : ''}
        </span>
        <UiButton
          size="sm"
          variant="ghost"
          disabled={busy}
          title={`Release savepoint ${topSp}`}
          onclick={() => void handleReleaseSp()}
        >
          Release
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          disabled={busy}
          title={`Rollback to savepoint ${topSp}`}
          onclick={() => void handleRollbackSp()}
        >
          Undo SP
        </UiButton>
      {/if}
      {#if onCommitTx}
        <UiButton size="sm" variant="ghost" disabled={busy} onclick={onCommitTx}>Commit</UiButton>
      {/if}
      {#if onRollbackTx}
        <UiButton size="sm" variant="ghost" disabled={busy} onclick={onRollbackTx}>Rollback</UiButton>
      {/if}
    </div>
  {:else if !isReadOnly || connId || onBeginTxWithOptions}
    <div class="tx-group" role="group" aria-label="Transaction start options">
      <UiSelect
        compact
        ariaLabel="Transaction isolation level"
        items={ISO_ITEMS}
        value={isolation}
        onValueChange={(v) => (isolation = v || 'default')}
        className="tx-iso-sel"
      />
      <UiButton
        size="sm"
        variant={effectiveRO ? 'primary' : 'ghost'}
        disabled={isReadOnly || busy}
        ariaPressed={effectiveRO}
        title={isReadOnly ? 'Connection is read-only' : 'Toggle read-only transaction'}
        onclick={() => (readOnlyTx = !readOnlyTx)}
      >
        RO
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        disabled={busy || (isReadOnly && !connId && !onBeginTxWithOptions)}
        onclick={() => void handleBegin()}
      >
        Begin Tx
      </UiButton>
    </div>
  {/if}
  {#if txErr}
    <span class="tx-err" role="alert" title={txErr}>{txErr}</span>
  {/if}
{/if}

<style>
  .tx-group {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  :global(.tx-iso-sel) {
    min-width: 108px;
    max-width: 124px;
  }
  .sp-in {
    width: 72px;
    height: var(--input-h-sm);
    padding: 0 5px;
    font-size: 0.7857rem;
  }
  .sp-badge {
    border: 1px solid var(--border);
    color: var(--text-2);
  }
  .tx-err {
    font-size: 0.7857rem;
    color: var(--red);
    max-width: 160px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
