<script lang="ts">
  import { UiButton, UiCodeEditor, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import { redisApi, type RedisConnection, type RedisPipelineCmdResult } from '../../modules/redis/api';
  import { formatLuaOutput, parsePipelineCommands, splitLuaList } from './redisV2Helpers';

  interface Props {
    conn: RedisConnection | null;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { conn, onGuardMutation, onLog }: Props = $props();

  const SUB_TABS: UiTabItem[] = [
    { id: 'lua', label: 'Lua Script' },
    { id: 'pipeline', label: 'Pipeline Batch' },
  ];

  let subTab = $state<'lua' | 'pipeline'>('lua');
  let luaScript = $state("return { redis.call('PING'), ARGV[1] or 'ok' }");
  let luaKeysText = $state('');
  let luaArgsText = $state('');
  let luaResult = $state('');
  let luaErr = $state('');
  let luaRunning = $state(false);

  let pipelineText = $state('PING\nDBSIZE');
  let pipelineResults = $state.raw<RedisPipelineCmdResult[]>([]);
  let pipelineErr = $state('');
  let pipelineRunning = $state(false);
  let lastConnId = '';
  let luaSeq = 0;
  let pipeSeq = 0;

  const isRO = $derived(Boolean(conn?.readOnly));
  const isProdRW = $derived(Boolean(conn && isProdEnv(conn.env) && !conn.readOnly));

  $effect(() => {
    const id = conn?.id ?? '';
    if (id !== lastConnId) {
      lastConnId = id;
      luaSeq++;
      pipeSeq++;
      luaResult = '';
      luaErr = '';
      luaRunning = false;
      pipelineResults = [];
      pipelineErr = '';
      pipelineRunning = false;
    }
  });

  async function execLua(confirmProd: boolean) {
    if (!conn || !luaScript.trim()) return;
    const connId = conn.id;
    const keys = splitLuaList(luaKeysText);
    const args = splitLuaList(luaArgsText);
    const seq = ++luaSeq;
    luaRunning = true;
    luaErr = '';
    luaResult = '';
    try {
      const out = await redisApi.redisEvalLua(connId, luaScript, keys, args, confirmProd);
      if (seq !== luaSeq || conn?.id !== connId) return;
      luaResult = formatLuaOutput(out);
      onLog('redis', 'ok', `Lua ${isRO ? 'EVAL_RO' : 'EVAL'} completed (${keys.length} key(s))`);
    } catch (err) {
      if (seq !== luaSeq || conn?.id !== connId) return;
      luaErr = String(err);
      onLog('redis', 'err', `Lua eval failed: ${luaErr}`);
    } finally {
      if (seq === luaSeq) luaRunning = false;
    }
  }

  function requestRunLua() {
    if (!conn || !luaScript.trim() || luaRunning) return;
    if (isProdRW) {
      onGuardMutation(
        'Run Lua script on production?',
        `Execute EVAL on production Redis "${conn.label}"? Scripts can mutate multiple keys atomically.`,
        'Run Lua',
        execLua,
      );
      return;
    }
    void execLua(false);
  }

  async function execPipeline(confirmProd: boolean) {
    if (!conn) return;
    const cmds = parsePipelineCommands(pipelineText);
    if (cmds.length === 0) {
      pipelineErr = 'Enter at least one Redis command (one per line).';
      return;
    }
    if (cmds.length > 100) {
      pipelineErr = `Too many commands (${cmds.length}). Maximum is 100 per batch.`;
      return;
    }
    const connId = conn.id;
    const seq = ++pipeSeq;
    pipelineRunning = true;
    pipelineErr = '';
    try {
      const res = await redisApi.redisRunPipeline(connId, cmds, confirmProd);
      if (seq !== pipeSeq || conn?.id !== connId) return;
      pipelineResults = res;
      const okCount = res.filter((r) => r.ok).length;
      onLog('redis', okCount === res.length ? 'ok' : 'warn', `Pipeline ran ${okCount}/${res.length} command(s)`);
    } catch (err) {
      if (seq !== pipeSeq || conn?.id !== connId) return;
      pipelineErr = String(err);
      onLog('redis', 'err', `Pipeline failed: ${pipelineErr}`);
    } finally {
      if (seq === pipeSeq) pipelineRunning = false;
    }
  }

  function requestRunPipeline() {
    if (!conn || pipelineRunning) return;
    const cmds = parsePipelineCommands(pipelineText);
    if (cmds.length === 0) {
      pipelineErr = 'Enter at least one Redis command (one per line).';
      return;
    }
    if (isProdRW) {
      onGuardMutation(
        'Run pipeline on production?',
        `Execute ${cmds.length} command(s) on production Redis "${conn.label}"?`,
        'Run pipeline',
        execPipeline,
      );
      return;
    }
    void execPipeline(false);
  }
</script>

<section class="wb-pane lp-pane">
  {#if !conn}
    <UiEmptyState
      centered
      icon="code"
      title="No Redis connection selected"
      description="Select or create a Redis connection to run Lua scripts or pipelined command batches."
    />
  {:else}
    <div class="wb-pane-head lp-head">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Lua and pipeline mode"
        items={SUB_TABS}
        value={subTab}
        onValueChange={(v) => (subTab = v as 'lua' | 'pipeline')}
      />
      <div class="row-gap-sm">
        {#if isRO}
          <span class="badge warn">{subTab === 'lua' ? 'EVAL_RO' : 'Read-only'}</span>
        {/if}
        {#if subTab === 'lua'}
          <UiButton
            size="sm"
            variant="primary"
            icon="play"
            loading={luaRunning}
            disabled={luaRunning || !luaScript.trim()}
            onclick={requestRunLua}
          >
            Run script
          </UiButton>
        {:else}
          <UiButton
            size="sm"
            variant="primary"
            icon="play"
            loading={pipelineRunning}
            disabled={pipelineRunning || !pipelineText.trim()}
            onclick={requestRunPipeline}
          >
            Run pipeline
          </UiButton>
        {/if}
      </div>
    </div>

    {#if subTab === 'lua'}
      <div class="lp-grid">
        <div class="lp-col">
          <div class="sec-cap muted">Lua script (Ctrl+Enter to run)</div>
          <UiCodeEditor
            ariaLabel="Redis Lua script"
            lang="text"
            minHeight="200px"
            bind:value={luaScript}
            onRun={requestRunLua}
          />
          <div class="lua-inputs">
            <label class="lp-field">
              <span class="lp-lbl muted">KEYS (comma or newline)</span>
              <input
                class="ui-input mono sm-in"
                type="text"
                placeholder="user:1, counter:hits"
                bind:value={luaKeysText}
              />
            </label>
            <label class="lp-field">
              <span class="lp-lbl muted">ARGV (comma or newline)</span>
              <input class="ui-input mono sm-in" type="text" placeholder="arg1, 42" bind:value={luaArgsText} />
            </label>
          </div>
        </div>
        <div class="lp-col">
          <div class="sec-cap muted">Output</div>
          {#if luaErr}
            <div class="inline-banner err" role="alert">{luaErr}</div>
          {/if}
          {#if luaResult}
            <UiCodeEditor ariaLabel="Lua eval output" lang="json" readOnly minHeight="220px" value={luaResult} />
          {:else if !luaErr}
            <UiEmptyState
              centered
              icon="terminal"
              title="No script output yet"
              description={isRO
                ? 'Runs via EVAL_RO on read-only connections (Redis 7+).'
                : 'Click Run script to evaluate Lua on the active connection.'}
            />
          {/if}
        </div>
      </div>
    {:else}
      <div class="lp-grid">
        <div class="lp-col">
          <div class="sec-cap muted">Commands (one per line, max 100, # comments ignored)</div>
          <UiCodeEditor
            ariaLabel="Redis pipeline commands"
            lang="text"
            minHeight="240px"
            bind:value={pipelineText}
            onRun={requestRunPipeline}
          />
        </div>
        <div class="lp-col">
          <div class="sec-cap muted">
            <span>Results (redacted)</span>
            {#if pipelineResults.length > 0}
              <span class="mono">{pipelineResults.length} cmd(s)</span>
            {/if}
          </div>
          {#if pipelineErr}
            <div class="inline-banner err" role="alert">{pipelineErr}</div>
          {/if}
          {#if pipelineResults.length === 0 && !pipelineErr}
            <UiEmptyState
              centered
              icon="layers"
              title="No pipeline results"
              description="Run a batch of commands to view per-command redacted outcomes."
            />
          {:else}
            <div class="pipe-list">
              {#each pipelineResults as row, idx (`${idx}-${row.command}`)}
                <div class="pipe-row">
                  <div class="pipe-row-head">
                    <span class="badge {row.ok ? 'ok' : 'err'}">{row.ok ? 'OK' : 'ERR'}</span>
                    <span class="mono pipe-cmd">{row.command}</span>
                  </div>
                  {#if row.ok}
                    <pre class="mono pipe-out">{row.result ?? '(nil)'}</pre>
                  {:else}
                    <pre class="mono pipe-err">{row.error ?? 'Command failed'}</pre>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </div>
      </div>
    {/if}
  {/if}
</section>

<style>
  .lp-pane {
    height: 100%;
  }
  .lp-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .lp-grid {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    overflow: hidden;
  }
  .lp-col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
    border-right: 1px solid var(--border);
    background: var(--bg);
  }
  .lp-col:last-child {
    border-right: none;
  }
  .sec-cap {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .lua-inputs {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border-top: 1px solid var(--border);
    flex: none;
  }
  .lp-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .lp-lbl {
    font-size: 0.7857rem;
    font-weight: 500;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .pipe-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    flex: 1;
    min-height: 0;
  }
  .pipe-row {
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pipe-row-head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .pipe-cmd {
    font-size: 0.8571rem;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .pipe-out,
  .pipe-err {
    margin: 0;
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .pipe-out {
    color: var(--text-2);
  }
  .pipe-err {
    color: var(--red);
  }
</style>
