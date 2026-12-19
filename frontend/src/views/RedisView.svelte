<script lang="ts">
  import { onMount } from 'svelte';
  import { backend } from '../lib/backend';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import type { DBConnection, RedisKeyDetail, RedisKeyInfo } from '../lib/types';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
  }

  const VIEWER_PREVIEW_LIMIT = 64 * 1024;

  let { onLog }: Props = $props();
  let connections = $state<DBConnection[]>([]);
  let selectedId = $state(loadPref('redisConnId', ''));
  let pattern = $state('*');
  let keys = $state<RedisKeyInfo[]>([]);
  let detail = $state<RedisKeyDetail | null>(null);
  let cliCmd = $state('PING');
  let cliOut = $state('');
  let errMsg = $state('');
  let label = $state('local-redis');
  let host = $state('127.0.0.1');
  let port = $state(6379);
  let env = $state<'local' | 'staging' | 'production'>('local');
  let readOnly = $state(false);
  let password = $state('');
  let scanning = $state(false);
  let inspecting = $state(false);
  let cliRunning = $state(false);
  let scanSeq = 0;
  let inspectSeq = 0;
  let cliSeq = 0;

  const redisConns = $derived(connections.filter((c) => c.engine === 'redis'));
  const detailPreview = $derived.by(() => {
    if (!detail) return 'Select a key from SCAN results to preview its formatted value.';
    if (detail.value.length <= VIEWER_PREVIEW_LIMIT) return detail.value;
    return `${detail.value.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${detail.value.length} chars; use Copy for full value)`;
  });
  const cliOutPreview = $derived.by(() => {
    if (!cliOut) return '';
    if (cliOut.length <= VIEWER_PREVIEW_LIMIT) return cliOut;
    return `${cliOut.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${cliOut.length} chars)`;
  });

  function selectConn(id: string) {
    selectedId = id;
    savePref('redisConnId', id);
    scanSeq++;
    inspectSeq++;
    cliSeq++;
    scanning = false;
    inspecting = false;
    cliRunning = false;
    keys = [];
    detail = null;
    cliOut = '';
    errMsg = '';
  }

  async function refresh() {
    connections = await backend.listDBConnections();
    if (redisConns.length > 0 && !redisConns.some((c) => c.id === selectedId)) {
      selectConn(redisConns[0].id);
    }
  }

  async function addConn() {
    errMsg = '';
    if (!label.trim() || !host.trim()) {
      errMsg = 'Enter both a label and host for the Redis connection.';
      return;
    }
    const pw = password;
    const targetEnv = env;
    const targetReadOnly = targetEnv === 'production' ? true : readOnly;
    try {
      const saved = await backend.saveDBConnection({
        id: '',
        label: label.trim(),
        engine: 'redis',
        host: host.trim(),
        port: Number(port),
        username: '',
        databaseName: '0',
        filePath: '',
        secretRef: '',
        sshHostId: '',
        env: targetEnv,
        readOnly: targetReadOnly,
      }, pw);
      env = 'local';
      readOnly = false;
      selectConn(saved.id);
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      password = '';
    }
  }

  async function scan() {
    if (!selectedId) return;
    const connId = selectedId;
    const seq = ++scanSeq;
    scanning = true;
    errMsg = '';
    try {
      const res = await backend.redisScan(connId, pattern, 0, 100);
      if (seq !== scanSeq) return;
      keys = res.keys;
    } catch (err) {
      if (seq !== scanSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === scanSeq) scanning = false;
    }
  }

  async function inspect(k: string) {
    if (!selectedId) return;
    const connId = selectedId;
    const seq = ++inspectSeq;
    inspecting = true;
    try {
      const res = await backend.redisGetKey(connId, k);
      if (seq !== inspectSeq) return;
      detail = res;
    } catch (err) {
      if (seq !== inspectSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === inspectSeq) inspecting = false;
    }
  }

  async function runCli() {
    if (!selectedId || cliRunning) return;
    const connId = selectedId;
    const seq = ++cliSeq;
    cliRunning = true;
    errMsg = '';
    try {
      const out = await backend.redisExec(connId, cliCmd);
      if (seq !== cliSeq) return;
      cliOut = out;
    } catch (err) {
      if (seq !== cliSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === cliSeq) cliRunning = false;
    }
  }

  onMount(refresh);
</script>

<div class="page-head">
  <div>
    <h1>Redis</h1>
    <p class="page-sub">Cursor-based SCAN browser with typed value preview, TTL, and Safe Mode console (KEYS * and FLUSH disabled).</p>
  </div>
  <div class="actions">
    <input class="in" placeholder="Pattern (e.g. session:*)" bind:value={pattern} />
    <button class="btn btn-primary" type="button" disabled={!selectedId || scanning} onclick={scan}>{scanning ? 'Scanning…' : 'SCAN'}</button>
  </div>
</div>

{#if errMsg}
  <div class="err-box">{errMsg}</div>
{/if}

<div class="split-2">
  <section class="panel">
    <div class="panel-head"><span>Connections and keys</span><span class="mono muted">{keys.length} loaded</span></div>
    <div class="panel-body stack">
      <div class="conn-grid">
        <label class="field"><span>Label</span><input class="in" placeholder="local-redis" bind:value={label} /></label>
        <label class="field"><span>Host</span><input class="in" placeholder="127.0.0.1" bind:value={host} /></label>
        <label class="field"><span>Port</span><input class="in" type="number" bind:value={port} /></label>
        <label class="field"><span>Password (Keyring)</span><input class="in" type="password" placeholder="Optional" bind:value={password} /></label>
        <label class="field">
          <span>Environment</span>
          <select
            class="in"
            bind:value={env}
            onchange={() => {
              if (env === 'production') readOnly = true;
            }}
          >
            <option value="local">local</option>
            <option value="staging">staging</option>
            <option value="production">production</option>
          </select>
        </label>
        <div class="conn-actions">
          <label class="chk"><input type="checkbox" bind:checked={readOnly} /> Read-only</label>
          <button class="btn btn-sm btn-primary" type="button" onclick={addConn}>Add</button>
        </div>
      </div>
      {#if redisConns.length > 0}
        <label class="field">
          <span>Active connection</span>
          <select class="in" value={selectedId} onchange={(e) => selectConn((e.currentTarget as HTMLSelectElement).value)}>
            {#each redisConns as c (c.id)}
              <option value={c.id}>{c.label} ({c.host}:{c.port}) [{c.env}{c.readOnly ? ', ro' : ''}]</option>
            {/each}
          </select>
        </label>
      {/if}
      <div class="key-list">
        {#if keys.length === 0}
          <div class="empty-state">
            <p>{selectedId ? 'No keys loaded for this pattern.' : 'Add a Redis connection above, then run SCAN.'}</p>
            {#if selectedId}
              <button class="btn btn-sm" type="button" disabled={scanning} onclick={scan}>{scanning ? 'Scanning…' : 'Run SCAN'}</button>
            {/if}
          </div>
        {:else}
          {#each keys as k (k.key)}
            <button class="key-row" type="button" onclick={() => inspect(k.key)}>
              <span class="mono">{k.key}</span>
              <span class="badge off">{k.type}</span>
            </button>
          {/each}
        {/if}
      </div>
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>{detail ? detail.key : 'Key inspector'}{inspecting ? ' (loading…)' : ''}</span>
      {#if detail}
        <div class="actions">
          <span class="badge ok">{detail.type} | TTL {detail.ttlMs < 0 ? 'none' : `${Math.round(detail.ttlMs / 1000)}s`}</span>
          <button class="btn btn-sm" type="button" onclick={() => detail && copyText(detail.value).then((ok) => ok && onLog('redis', 'ok', 'Value copied'))}>Copy</button>
        </div>
      {/if}
    </div>
    <pre class="viewer">{detailPreview}</pre>
    <div class="cli">
      <input class="in" style="flex:1;font-family:var(--font-mono);" bind:value={cliCmd} onkeydown={(e) => { if (e.key === 'Enter' && !cliRunning) runCli(); }} />
      <button class="btn btn-sm" type="button" disabled={!selectedId || cliRunning} onclick={runCli}>{cliRunning ? 'Running…' : 'Run CLI'}</button>
    </div>
    {#if cliOut}
      <pre class="viewer" style="min-height:80px;border-top:1px solid var(--border);">{cliOutPreview}</pre>
    {/if}
  </section>
</div>

<style>
  .split-2 { display: grid; grid-template-columns: 1fr 1.2fr; gap: 16px; }
  .stack { display: flex; flex-direction: column; gap: 10px; }
  .cli { display: flex; gap: 8px; align-items: center; }
  .conn-grid { display: grid; grid-template-columns: 1fr 1fr 78px; gap: 8px; }
  .conn-actions { display: flex; align-items: flex-end; justify-content: space-between; gap: 8px; padding-bottom: 2px; }
  .chk { display: flex; align-items: center; gap: 5px; font-size: 12px; color: var(--text-2); height: 28px; white-space: nowrap; }
  .field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-2); }
  .cli { padding: 10px 14px; border-top: 1px solid var(--border); }
  .in { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .key-list { display: flex; flex-direction: column; gap: 4px; max-height: 360px; overflow-y: auto; }
  .key-row { display: flex; justify-content: space-between; align-items: center; padding: 8px 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); text-align: left; }
  .viewer { margin: 0; padding: 14px; min-height: 240px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 13px; white-space: pre-wrap; overflow-x: auto; }
  .err-box { padding: 10px 14px; border-radius: 5px; background: var(--red-bg); color: var(--red); border: 1px solid var(--red-border); }
  @media (max-width: 1080px) { .split-2 { grid-template-columns: 1fr; } }
</style>
