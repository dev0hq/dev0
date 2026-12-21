<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { redisApi } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    conn: DBConnection | null;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  const MAX_BITMAP_OFFSET = 1 << 24;
  const UNIT_OPTIONS: UiSelectItem[] = [
    { value: 'BYTE', label: 'BYTE' },
    { value: 'BIT', label: 'BIT' },
  ];
  const BIT_VALUE_OPTIONS: UiSelectItem[] = [
    { value: '1', label: '1 (set)' },
    { value: '0', label: '0 (clear)' },
  ];

  let { conn, onLog, onGuardMutation }: Props = $props();

  // HyperLogLog state
  let hllKeysInput = $state('');
  let hllCountOut = $state('');
  let hllAddKey = $state('');
  let hllAddElements = $state('');
  let hllBusy = $state(false);
  let hllErr = $state('');

  // Bitmap state
  let bitKey = $state('');
  let bitStart = $state('0');
  let bitEnd = $state('-1');
  let bitUnit = $state('BYTE');
  let bitOffset = $state('0');
  let bitSetVal = $state('1');
  let bitOut = $state('');
  let bitBusy = $state(false);
  let bitErr = $state('');

  let hllSeq = 0;
  let bitSeq = 0;
  let lastConnId = '';

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      hllSeq++;
      bitSeq++;
      hllCountOut = '';
      hllErr = '';
      bitOut = '';
      bitErr = '';
      hllBusy = false;
      bitBusy = false;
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

  async function runBitCount() {
    if (!conn || !bitKey.trim()) return;
    const key = bitKey.trim();
    const start = Number(bitStart);
    const end = Number(bitEnd);
    if (!Number.isInteger(start) || !Number.isInteger(end)) {
      bitErr = 'BITCOUNT start and end must be integers.';
      return;
    }
    const connId = conn.id;
    const seq = ++bitSeq;
    bitBusy = true;
    bitErr = '';
    try {
      const count = await redisApi.redisBitCount(connId, key, start, end, bitUnit === 'BIT');
      if (seq !== bitSeq || conn?.id !== connId) return;
      bitOut = `BITCOUNT ${key} ${start} ${end} ${bitUnit} = ${count}`;
    } catch (err) {
      if (seq === bitSeq && conn?.id === connId) bitErr = String(err);
    } finally {
      if (seq === bitSeq) bitBusy = false;
    }
  }

  function parseOffset(): number | null {
    const off = Number(bitOffset);
    if (!Number.isInteger(off) || off < 0 || off > MAX_BITMAP_OFFSET) {
      bitErr = `Offset must be an integer between 0 and ${MAX_BITMAP_OFFSET}.`;
      return null;
    }
    return off;
  }

  async function runGetBit() {
    if (!conn || !bitKey.trim()) return;
    const off = parseOffset();
    if (off === null) return;
    const connId = conn.id;
    const key = bitKey.trim();
    const seq = ++bitSeq;
    bitBusy = true;
    bitErr = '';
    try {
      const val = await redisApi.redisGetBit(connId, key, off);
      if (seq !== bitSeq || conn?.id !== connId) return;
      bitOut = `GETBIT ${key} ${off} = ${val}`;
    } catch (err) {
      if (seq === bitSeq && conn?.id === connId) bitErr = String(err);
    } finally {
      if (seq === bitSeq) bitBusy = false;
    }
  }

  function requestSetBit() {
    if (!conn || conn.readOnly || !bitKey.trim()) return;
    const off = parseOffset();
    if (off === null) return;
    const val = bitSetVal === '1' ? 1 : 0;
    const connId = conn.id;
    const key = bitKey.trim();
    onGuardMutation(
      `SETBIT "${key}"?`,
      `Set bit offset ${off} to ${val} on "${key}" (${conn.label} [${conn.env}])?`,
      'Run SETBIT',
      async (confirmProd) => {
        const seq = ++bitSeq;
        bitBusy = true;
        bitErr = '';
        try {
          const prev = await redisApi.redisSetBit(connId, key, off, val, confirmProd);
          if (seq !== bitSeq || conn?.id !== connId) return;
          bitOut = `SETBIT ${key} ${off} ${val} -> prev ${prev}`;
          onLog('redis', 'ok', `SETBIT ${key} ${off} ${val} (prev=${prev})`);
        } catch (err) {
          if (seq === bitSeq && conn?.id === connId) bitErr = String(err);
        } finally {
          if (seq === bitSeq) bitBusy = false;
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

  <section class="tool-card">
    <div class="card-head">
      <h3 class="card-title">Bitmap</h3>
      <span class="mono muted card-meta meta-row">
        <span>BITCOUNT</span><span>GETBIT</span><span>SETBIT</span><span>max offset 16,777,216</span>
      </span>
    </div>

    {#if bitErr}
      <div class="inline-banner err" role="alert">
        <span class="err-wrap">{bitErr}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Dismiss bitmap error"
          onclick={() => (bitErr = '')}
        />
      </div>
    {/if}

    <div class="inline-form">
      <div class="flex-1 min-w-0">
        <UiFormField label="Bitmap key" forId="bit-key">
          <input id="bit-key" class="ui-input mono" placeholder="flags:daily" bind:value={bitKey} />
        </UiFormField>
      </div>
      <UiFormField label="Start" forId="bit-start">
        <input id="bit-start" class="ui-input mono num-sm" type="number" bind:value={bitStart} />
      </UiFormField>
      <UiFormField label="End" forId="bit-end">
        <input id="bit-end" class="ui-input mono num-sm" type="number" bind:value={bitEnd} />
      </UiFormField>
      <UiFormField label="Unit" forId="bit-unit">
        <UiSelect
          id="bit-unit"
          compact
          ariaLabel="BITCOUNT unit"
          items={UNIT_OPTIONS}
          value={bitUnit}
          onValueChange={(v) => (bitUnit = v)}
        />
      </UiFormField>
      <UiButton variant="primary" size="sm" disabled={!conn || !bitKey.trim() || bitBusy} onclick={runBitCount}>
        BITCOUNT
      </UiButton>
    </div>

    <div class="inline-form">
      <UiFormField label="Offset" forId="bit-offset">
        <input
          id="bit-offset"
          class="ui-input mono offset-in"
          type="number"
          min="0"
          max={MAX_BITMAP_OFFSET}
          bind:value={bitOffset}
        />
      </UiFormField>
      <UiButton size="sm" disabled={!conn || !bitKey.trim() || bitBusy} onclick={runGetBit}>GETBIT</UiButton>
      {#if conn && !conn.readOnly}
        <UiFormField label="Value" forId="bit-val">
          <UiSelect
            id="bit-val"
            compact
            ariaLabel="SETBIT value"
            items={BIT_VALUE_OPTIONS}
            value={bitSetVal}
            onValueChange={(v) => (bitSetVal = v)}
          />
        </UiFormField>
        <UiButton size="sm" disabled={!conn || !bitKey.trim() || bitBusy} onclick={requestSetBit}>SETBIT</UiButton>
      {/if}
    </div>

    {#if bitOut}
      <pre class="result-out">{bitOut}</pre>
    {/if}
  </section>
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
  .num-sm {
    width: 72px;
  }
  .offset-in {
    width: 120px;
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
