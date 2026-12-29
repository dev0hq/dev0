<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiFormField, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { DBConnection } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';
  import { sitesApi, type WorktreeStack } from '../../modules/sites/api';
  import { isProdDbEnv, isSafeHostname } from './sitesViewHelpers';

  interface Props {
    stacks: WorktreeStack[];
    selectedDomain?: string;
    loading?: boolean;
    onOpenLaunch?: () => void;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { stacks, selectedDomain = '', loading = false, onOpenLaunch, onRefresh, onLog }: Props = $props();

  let showAll = $state(false);
  let teardownTarget = $state<WorktreeStack | null>(null);
  let teardownMessage = $state('');
  let teardownHasPre = $state(false);
  let forceTeardown = $state(false);
  let runPreHooks = $state(false);
  let redisConnId = $state('');
  let confirmProdTeardown = $state(false);
  let redisConnections = $state.raw<DBConnection[]>([]);
  let busyId = $state('');
  let errMsg = $state('');

  const redisConnItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Skip Redis prefix cleanup' },
    ...redisConnections.map((c) => ({
      value: c.id,
      label: `${c.label}${c.env ? ` (${c.env})` : ''}${isProdDbEnv(c.env) ? ' [PROD]' : ''}`,
    })),
  ]);
  const selectedRedisConn = $derived(redisConnections.find((c) => c.id === redisConnId) ?? null);
  const selectedRedisIsProd = $derived(Boolean(selectedRedisConn && isProdDbEnv(selectedRedisConn.env)));

  const visibleStacks = $derived.by(() => {
    if (showAll || !selectedDomain) return stacks;
    const low = selectedDomain.toLowerCase();
    return stacks.filter((s) => s.siteDomain.toLowerCase() === low || s.domain.toLowerCase() === low);
  });

  function openStackUrl(stack: WorktreeStack) {
    if (!isSafeHostname(stack.domain)) {
      onLog('worktree', 'err', `Blocked unsafe worktree domain: ${stack.domain}`);
      return;
    }
    const url = `${stack.tlsEnabled ? 'https' : 'http'}://${stack.domain}`;
    void coreApi.openURL(url).catch((err) => onLog('worktree', 'err', String(err)));
  }

  function resetTeardown() {
    teardownTarget = null; forceTeardown = false; runPreHooks = false; redisConnId = ''; confirmProdTeardown = false; errMsg = '';
  }

  async function openTeardown(stack: WorktreeStack) {
    resetTeardown();
    teardownHasPre = false;
    teardownMessage = `Tear down "${stack.domain}"?`;
    teardownTarget = stack;
    if (stack.redisPrefix) {
      void databaseApi.listDBConnections().then((list) => {
        redisConnections = list.filter((c) => c.engine.toLowerCase() === 'redis');
      }).catch(() => { redisConnections = []; });
    }
    try {
      const prompt = await sitesApi.getWorktreeTeardownPrompt(stack.id, false);
      if (teardownTarget?.id === stack.id) {
        teardownMessage = prompt.message || teardownMessage;
        teardownHasPre = Boolean(prompt.hasPreTeardown);
      }
    } catch { /* default copy */ }
  }

  async function confirmTeardown() {
    const tgt = teardownTarget;
    if (!tgt || busyId) return;
    busyId = tgt.id; errMsg = '';
    try {
      await sitesApi.teardownWorktreeStackWithOptions(tgt.id, forceTeardown, confirmProdTeardown, runPreHooks, redisConnId);
      onLog('worktree', 'ok', `Tore down worktree stack ${tgt.domain}`);
      resetTeardown();
      onRefresh();
    } catch (err) {
      const msg = String(err); errMsg = msg;
      onLog('worktree', 'err', `Teardown failed for ${tgt.domain}: ${msg}`);
    } finally { busyId = ''; }
  }
</script>

<section class="wb-section wt-section">
  <div class="section-head">
    <div class="row-gap-sm">
      <Icon name="layers" size={14} />
      <h2 class="section-title">Worktree stacks</h2>
      <span class="mono muted wt-count">{visibleStacks.length}</span>
    </div>
    <div class="row-gap-sm">
      {#if selectedDomain && stacks.length > 0}
        <UiButton size="sm" variant="ghost" active={showAll} ariaPressed={showAll} onclick={() => (showAll = !showAll)}>
          {showAll ? 'This site' : `All (${stacks.length})`}
        </UiButton>
      {/if}
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} onclick={onRefresh}>Refresh</UiButton>
      {#if onOpenLaunch}
        <UiButton size="sm" variant="primary" icon="plus" onclick={onOpenLaunch}>New stack</UiButton>
      {/if}
    </div>
  </div>

  {#if visibleStacks.length === 0}
    <UiEmptyState
      icon="layers"
      title="No active worktree stacks"
      description={selectedDomain && !showAll
        ? `Launch an ephemeral branch environment for ${selectedDomain} with an isolated .env and optional DB clone.`
        : 'No ephemeral branch worktree stacks are currently provisioned.'}
    >
      {#snippet action()}
        {#if onOpenLaunch}
          <UiButton size="sm" variant="primary" icon="plus" onclick={onOpenLaunch}>Launch Worktree Stack</UiButton>
        {/if}
      {/snippet}
    </UiEmptyState>
  {:else}
    <div class="flat-list wt-list">
      {#each visibleStacks as stack (stack.id)}
        {@const url = `${stack.tlsEnabled ? 'https' : 'http'}://${stack.domain}`}
        <div class="wt-row">
          <div class="wt-main min-w-0">
            <div class="wt-top">
              <UiStatusDot tone={stack.status === 'active' ? 'ok' : 'err'} title={stack.status} />
              <button
                class="link-btn mono wt-url truncate"
                type="button"
                title="Open {url}"
                onclick={() => openStackUrl(stack)}
              >
                {stack.domain}
              </button>
              <span class="wt-pill mono">{stack.tlsEnabled ? 'HTTPS' : 'HTTP'}</span>
              <span class="wt-pill wt-branch mono" title="Branch {stack.branch}">
                <Icon name="git-branch" size={11} />
                <span>{stack.branch}</span>
              </span>
            </div>

            <div class="wt-meta mono">
              {#if showAll || !selectedDomain}
                <span class="muted">parent: {stack.siteDomain}</span>
              {/if}
              {#if stack.clonedDb}
                <span class="wt-db" title={stack.clonedDbPath || stack.clonedDb}>
                  {stack.dbEngine ? `${stack.dbEngine}: ` : 'db: '}{stack.clonedDb}
                </span>
              {:else}
                <span class="muted">no DB clone</span>
              {/if}
              {#if stack.redisPrefix}
                <span class="muted" title="REDIS_PREFIX">redis: {stack.redisPrefix}</span>
              {/if}
            </div>
            <div class="wt-path mono muted truncate" title={stack.worktreePath}>{stack.worktreePath}</div>
          </div>

          <div class="wt-actions">
            <UiButton
              variant="icon"
              size="sm"
              icon="external"
              ariaLabel="Open {url}"
              title="Open {url}"
              onclick={() => openStackUrl(stack)}
            />
            <UiButton
              size="sm"
              variant="danger"
              icon="trash"
              disabled={busyId === stack.id}
              onclick={() => void openTeardown(stack)}
            >
              Teardown
            </UiButton>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

<UiAlertDialog
  open={teardownTarget !== null}
  title={`Teardown "${teardownTarget?.domain ?? ''}"?`}
  description={teardownMessage ||
    'This removes the linked Git worktree, leaf TLS certificate, registered site route, and metadata record.'}
  dismissible={busyId === ''}
  onClose={resetTeardown}
>
  {#snippet body()}
    {#if teardownTarget}
      <div class="wt-td-details mono">
        <div><strong>Worktree:</strong> {teardownTarget.worktreePath}</div>
        {#if teardownTarget.clonedDb}
          <div class="wt-td-warn">
            <strong>Cloned DB (will be dropped):</strong>
            {teardownTarget.clonedDb}
            {#if teardownTarget.dbEngine}({teardownTarget.dbEngine}){/if}
          </div>
        {/if}
        {#if teardownTarget.redisPrefix}
          <div><strong>Redis prefix:</strong> {teardownTarget.redisPrefix}</div>
        {/if}
      </div>
    {/if}
    {#if teardownTarget?.redisPrefix}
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
    {#if teardownHasPre}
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
      <div class="wt-err" role="alert">{errMsg}</div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton
      size="sm"
      variant="ghost"
      disabled={busyId !== ''}
      onclick={() => {
        teardownTarget = null;
        forceTeardown = false;
        errMsg = '';
      }}
    >
      Cancel
    </UiButton>
    <UiButton size="sm" variant="danger" icon="trash" loading={busyId !== ''} onclick={() => void confirmTeardown()}>
      Teardown stack
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .wt-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .wt-count {
    font-size: 0.7857rem;
  }
  .wt-list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
  }
  .wt-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    min-width: 0;
  }
  .wt-row:last-child {
    border-bottom: none;
  }
  .wt-main {
    display: flex;
    flex-direction: column;
    gap: 4px;
    flex: 1;
  }
  .wt-top {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }
  .wt-url {
    font-size: 0.9286rem;
    font-weight: 600;
    color: var(--text);
    text-align: left;
  }
  .wt-url:hover {
    color: var(--accent);
    text-decoration: underline;
  }
  .wt-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .wt-branch {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--accent);
  }
  .wt-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 0.7857rem;
  }
  .wt-db {
    color: var(--teal);
  }
  .wt-path {
    font-size: 0.7857rem;
  }
  .wt-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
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
  .wt-err {
    padding: 8px 10px;
    border: 1px solid var(--red-border);
    border-radius: var(--radius-md);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
</style>
