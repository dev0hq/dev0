<script lang="ts">
  import { onMount } from 'svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import { backend } from '../lib/backend';
  import type { ExecResult, Site } from '../lib/types';

  interface Props {
    sites: Site[];
  }

  const MAX_OUTPUT_BYTES = 64 * 1024;

  let { sites }: Props = $props();
  let mode = $state<'interactive' | 'runner'>('interactive');
  let sessionSeq = $state(1);
  let sessionId = $derived(`local-${sessionSeq}`);
  let workDir = $state('.');
  let initialized = $state(false);
  let command = $state('');
  let output = $state('Ready. Run PowerShell commands rooted at any project directory.');
  let running = $state(false);
  let history = $state<ExecResult[]>([]);

  function formatOutputPreview(raw: string): string {
    if (raw.length <= MAX_OUTPUT_BYTES) return raw;
    return `${raw.slice(0, MAX_OUTPUT_BYTES)}\n\n…[output truncated at 64 KiB; ${raw.length} chars total]`;
  }

  function stripHistoryOutputs(items: ExecResult[]): ExecResult[] {
    return items.map((item) => ({ ...item, output: '' }));
  }

  function setMode(next: 'interactive' | 'runner') {
    if (mode === next) return;
    mode = next;
    if (next === 'interactive') sessionSeq += 1;
  }

  function selectHistoryItem(item: ExecResult) {
    const dirChanged = workDir !== item.workDir;
    workDir = item.workDir;
    command = item.command;
    if (dirChanged && mode === 'interactive') {
      sessionSeq += 1;
    }
  }

  async function runCmd() {
    if (!command.trim() || running) return;
    running = true;
    try {
      const res = await backend.runLocalCommand(workDir, command);
      output = `$ ${res.command}\n${formatOutputPreview(res.output || '(no output)')}\n[exit ${res.exitCode} in ${res.durationMs} ms]`;
      command = '';
      history = stripHistoryOutputs(await backend.localCommandHistory());
    } catch (err) {
      output = String(err);
    } finally {
      running = false;
    }
  }

  onMount(() => {
    let cancelled = false;
    if (sites.length > 0) {
      workDir = sites[0].path;
    }
    initialized = true;
    backend
      .localCommandHistory()
      .then((items) => {
        if (!cancelled) history = stripHistoryOutputs(items);
      })
      .catch(() => {
        // Leave history empty if unavailable.
      });
    return () => {
      cancelled = true;
    };
  });
</script>

<div class="page-head">
  <div>
    <h1>Terminal</h1>
    <p class="page-sub">Interactive Windows ConPTY shell (with active runtime PATH) or bounded command runner.</p>
  </div>
  <div class="actions">
    <button class="btn btn-sm" class:btn-primary={mode === 'interactive'} type="button" onclick={() => setMode('interactive')}>Interactive (ConPTY)</button>
    <button class="btn btn-sm" class:btn-primary={mode === 'runner'} type="button" onclick={() => setMode('runner')}>Command runner</button>
    {#if mode === 'interactive'}
      <button class="btn btn-sm" type="button" onclick={() => (sessionSeq += 1)}>Restart shell</button>
    {/if}
  </div>
</div>

<div class="bar">
  <select bind:value={workDir} onchange={() => { if (mode === 'interactive') sessionSeq += 1; }}>
    <option value=".">Current folder</option>
    {#each sites as site (site.path)}
      <option value={site.path}>{site.domain} ({site.path})</option>
    {/each}
  </select>
  {#if mode === 'runner'}
    <input
      type="text"
      placeholder="Command (e.g. git status, php -v, go test ./...)"
      bind:value={command}
      onkeydown={(e) => { if (e.key === 'Enter') runCmd(); }}
    />
    <button class="btn btn-primary" type="button" disabled={running} onclick={runCmd}>
      {running ? 'Running' : 'Run'}
    </button>
  {/if}
</div>

{#if mode === 'interactive'}
  <div class="panel term-panel">
    {#if initialized}
      {#key sessionId}
        <XTermPane
          dataEvent={`pty:data:${sessionId}`}
          exitEvent={`pty:exit:${sessionId}`}
          onStart={(cols, rows) => backend.startLocalPTY(sessionId, workDir, cols, rows)}
          onInput={(data) => backend.writeLocalPTY(sessionId, data)}
          onResize={(cols, rows) => backend.resizeLocalPTY(sessionId, cols, rows)}
          onClose={() => backend.closeLocalPTY(sessionId)}
        />
      {/key}
    {/if}
  </div>
{:else}
  <div class="panel">
    <div class="panel-head"><span>Output</span><span class="mono muted">{workDir}</span></div>
    <pre class="term">{output}</pre>
  </div>
{/if}

{#if history.length > 0}
  <div class="panel">
    <div class="panel-head"><span>Recent commands</span><span class="mono muted">{history.length}</span></div>
    <div class="hist">
      {#each history as item, idx (`${idx}-${item.command}`)}
        <button class="hrow" type="button" onclick={() => selectHistoryItem(item)}>
          <span class="mono">{item.command}</span>
          <span class="badge {item.exitCode === 0 ? 'ok' : 'red'}">exit {item.exitCode} ({item.durationMs} ms)</span>
        </button>
      {/each}
    </div>
  </div>
{/if}

<style>
  .bar { display: flex; gap: 8px; }
  .bar select, .bar input { padding: 8px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .bar input { flex: 1; font-family: var(--font-mono); }
  .term { margin: 0; padding: 14px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 13px; line-height: 1.6; min-height: 280px; white-space: pre-wrap; overflow-x: auto; }
  .term-panel { overflow: hidden; min-height: 360px; }
  .hist { max-height: 220px; overflow-y: auto; }
  .hrow { width: 100%; display: flex; justify-content: space-between; align-items: center; padding: 9px 14px; border-bottom: 1px solid var(--border); text-align: left; }
  .hrow:hover { background: var(--surface-hover); }
  .hrow:last-child { border-bottom: none; }
</style>
