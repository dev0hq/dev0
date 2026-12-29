<script lang="ts">
  import { UiAlertDialog, UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';
  import { sitesApi, type WorktreeStack } from '../../modules/sites/api';
  import { isProdDbEnv } from './sitesViewHelpers';

  interface Props {
    target: WorktreeStack | null;
    message: string;
    hasPre: boolean;
    redisConnections: DBConnection[];
    onClose: () => void;
    onDone: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { target, message, hasPre, redisConnections, onClose, onDone, onLog }: Props = $props();

  let forceTeardown = $state(false);
  let runPreHooks = $state(false);
  let redisConnId = $state('');
  let confirmProdTeardown = $state(false);
  let busy = $state(false);
  let errMsg = $state('');

  $effect(() => {
    void target?.id;
    forceTeardown = false;
    runPreHooks = false;
    redisConnId = '';
    confirmProdTeardown = false;
    errMsg = '';
  });

  const redisConnItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Skip Redis prefix cleanup' },
    ...redisConnections.map((c) => ({
      value: c.id,
      label: `${c.label}${c.env ? ` (${c.env})` : ''}${isProdDbEnv(c.env) ? ' [PROD]' : ''}`,
    })),
  ]);
  const selectedRedisIsProd = $derived(isProdDbEnv(redisConnections.find((c) => c.id === redisConnId)?.env ?? ''));

  async function confirmTeardown() {
    if (!target || busy) return;
    busy = true;
    errMsg = '';
    try {
      await sitesApi.teardownWorktreeStackWithOptions(
        target.id,
        forceTeardown,
        confirmProdTeardown,
        runPreHooks,
        redisConnId,
      );
      onLog('worktree', 'ok', `Tore down worktree stack ${target.domain}`);
      onDone();
    } catch (err) {
      const msg = String(err);
      errMsg = msg;
      onLog('worktree', 'err', `Teardown failed for ${target.domain}: ${msg}`);
    } finally {
      busy = false;
    }
  }
</script>

<UiAlertDialog
  open={target !== null}
  title={`Teardown "${target?.domain ?? ''}"?`}
  description={message ||
    'This removes the linked Git worktree, leaf TLS certificate, registered site route, and metadata record.'}
  dismissible={!busy}
  {onClose}
>
  {#snippet body()}
    {#if target}
      <div class="wt-td-details mono">
        <div><strong>Worktree:</strong> {target.worktreePath}</div>
        {#if target.clonedDb}
          <div class="wt-td-warn">
            <strong>Cloned DB (will be dropped):</strong>
            {target.clonedDb}
            {#if target.dbEngine}({target.dbEngine}){/if}
          </div>
        {/if}
        {#if target.redisPrefix}
          <div><strong>Redis prefix:</strong> {target.redisPrefix}</div>
        {/if}
      </div>
    {/if}
    {#if target?.redisPrefix}
      <UiFormField label="Redis prefix cleanup connection (optional)" forId="wt-td-redis-conn">
        <UiSelect
          id="wt-td-redis-conn"
          fullWidth
          items={redisConnItems}
          value={redisConnId}
          onValueChange={(next) => {
            redisConnId = next;
            confirmProdTeardown = false;
          }}
        />
      </UiFormField>
      {#if selectedRedisIsProd}
        <label class="wt-check">
          <input type="checkbox" bind:checked={confirmProdTeardown} />
          <span>Confirm production Redis prefix cleanup</span>
        </label>
      {/if}
    {/if}
    {#if hasPre}
      <label class="wt-check">
        <input type="checkbox" bind:checked={runPreHooks} />
        <span>Run trusted <code>preTeardown</code> hooks before removal</span>
      </label>
    {/if}
    <label class="wt-check">
      <input type="checkbox" bind:checked={forceTeardown} />
      <span>Force teardown (ignore dirty files or missing DB connection)</span>
    </label>
    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={busy} onclick={onClose}>Cancel</UiButton>
    <UiButton size="sm" variant="danger" icon="trash" loading={busy} onclick={() => void confirmTeardown()}>
      Teardown stack
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .wt-td-details {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .wt-td-warn {
    color: var(--red);
  }
  .wt-check {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .wt-check input[type='checkbox'] {
    accent-color: var(--accent);
  }
</style>
