<script lang="ts">
  import { UiButton, UiFormField } from '../../components/ui';
  import { redisApi, type RedisConnection } from '../../modules/redis/api';
  import RedisBitmapCard from './RedisBitmapCard.svelte';

  interface Props {
    conn: RedisConnection | null;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  let { conn, onLog, onGuardMutation }: Props = $props();

  // HyperLogLog state
  let hllKeysInput = $state('');
  let hllCountOut = $state('');
  let hllAddKey = $state('');
  let hllAddElements = $state('');
  let hllBusy = $state(false);
  let hllErr = $state('');

  let hllSeq = 0;
  let lastConnId = '';

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      hllSeq++;
      hllCountOut = '';
      hllErr = '';
      hllBusy = false;
    }
  });

  function splitList(raw: string): string[] {
    return raw
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean);
  }

  async function runPFCount() {
    if (!conn) return;
    const keys = splitList(hllKeysInput);
    if (keys.length === 0) {
      hllErr = 'Enter one or more HyperLogLog keys.';
      return;
    }
    const connId = conn.id;
    const seq = ++hllSeq;
    hllBusy = true;
    hllErr = '';
    try {
      const count = await redisApi.redisPFCount(connId, keys);
      if (seq !== hllSeq || conn?.id !== connId) return;
      hllCountOut = `PFCOUNT (${keys.join(', ')}) = ${count}`;
    } catch (err) {
      if (seq === hllSeq && conn?.id === connId) hllErr = String(err);
    } finally {
      if (seq === hllSeq) hllBusy = false;
    }
  }

  function requestPFAdd() {
    if (!conn || conn.readOnly) return;
    const key = hllAddKey.trim();
    const elements = splitList(hllAddElements);
    if (!key || elements.length === 0) {
      hllErr = 'Enter a key and at least one element for PFADD.';
      return;
    }
    const connId = conn.id;
    onGuardMutation(
      `PFADD "${key}"?`,
      `Add ${elements.length} element(s) to HyperLogLog "${key}" on "${conn.label}" [${conn.env}]?`,
      'Run PFADD',
      async (confirmProd) => {
        const seq = ++hllSeq;
        hllBusy = true;
        hllErr = '';
        try {
          const changed = await redisApi.redisPFAdd(connId, key, elements, confirmProd);
          if (seq !== hllSeq || conn?.id !== connId) return;
          hllCountOut = `PFADD ${key} -> ${changed === 1 ? 'updated (1)' : 'unchanged (0)'}`;
          hllKeysInput = hllKeysInput.trim() || key;
          onLog('redis', 'ok', `PFADD ${key} (${elements.length} elements)`);
        } catch (err) {
          if (seq === hllSeq && conn?.id === connId) hllErr = String(err);
        } finally {
          if (seq === hllSeq) hllBusy = false;
        }
      },
    );
  }
</script>

<div class="prob-pane">
  <section class="tool-card">
    <div class="card-head">
      <h3 class="card-title">HyperLogLog</h3>
      <span class="mono muted card-meta meta-row"><span>PFCOUNT</span><span>PFADD</span></span>
    </div>

    {#if hllErr}
      <div class="inline-banner err" role="alert">
        <span class="err-wrap">{hllErr}</span>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss HLL error" onclick={() => (hllErr = '')} />
      </div>
    {/if}

    <form
      class="inline-form"
      onsubmit={(e) => {
        e.preventDefault();
        void runPFCount();
      }}
    >
      <div class="flex-1 min-w-0">
        <UiFormField label="Keys (comma or space separated)" forId="hll-count-keys">
          <input
            id="hll-count-keys"
            class="ui-input mono"
            placeholder="uv:2026-12-19, uv:2026-12-20"
            bind:value={hllKeysInput}
          />
        </UiFormField>
      </div>
      <UiButton variant="primary" size="sm" type="submit" disabled={!conn || hllBusy}>PFCOUNT</UiButton>
    </form>

    {#if conn && !conn.readOnly}
      <form
        class="inline-form"
        onsubmit={(e) => {
          e.preventDefault();
          requestPFAdd();
        }}
      >
        <UiFormField label="Target key" forId="hll-add-key">
          <input id="hll-add-key" class="ui-input mono key-sm" placeholder="uv:today" bind:value={hllAddKey} />
        </UiFormField>
        <div class="flex-1 min-w-0">
          <UiFormField label="Elements (comma or space separated)" forId="hll-add-els">
            <input id="hll-add-els" class="ui-input mono" placeholder="user:1, user:2" bind:value={hllAddElements} />
          </UiFormField>
        </div>
        <UiButton size="sm" type="submit" disabled={!conn || hllBusy}>PFADD</UiButton>
      </form>
    {/if}

    {#if hllCountOut}
      <pre class="result-out">{hllCountOut}</pre>
    {/if}
  </section>

  <RedisBitmapCard {conn} {onLog} {onGuardMutation} />
</div>

<style>
  .prob-pane {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 14px;
    background: var(--bg-deep);
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .tool-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .card-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
    border-bottom: 1px solid var(--border);
    padding-bottom: 8px;
  }
  .card-title {
    margin: 0;
    font-size: 1rem;
    font-weight: 600;
    color: var(--text);
  }
  .card-meta {
    font-size: 0.7857rem;
  }
  .meta-row {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
  }
  .inline-form {
    display: flex;
    align-items: flex-end;
    flex-wrap: wrap;
    gap: 8px;
  }
  .key-sm {
    width: 150px;
  }
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .result-out {
    margin: 0;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    color: var(--teal);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
