<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { redisApi, type RedisConnection } from '../../modules/redis/api';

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

  let bitKey = $state('');
  let bitStart = $state('0');
  let bitEnd = $state('-1');
  let bitUnit = $state('BYTE');
  let bitOffset = $state('0');
  let bitSetVal = $state('1');
  let bitOut = $state('');
  let bitBusy = $state(false);
  let bitErr = $state('');

  let bitSeq = 0;
  let lastConnId = '';

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      bitSeq++;
      bitOut = '';
      bitErr = '';
      bitBusy = false;
    }
  });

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
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss bitmap error" onclick={() => (bitErr = '')} />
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

<style>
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
