<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { httpApi, type CapturedExchange } from '../../modules/http/api';

  interface Props {
    exchange: CapturedExchange;
    onSaved: () => void;
    onCancel: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { exchange, onSaved, onCancel, onLog }: Props = $props();

  const KINDS: UiSelectItem[] = [
    { value: 'status', label: 'Status' },
    { value: 'header', label: 'Header' },
    { value: 'jsonPath', label: 'JSON path' },
    { value: 'bodyContains', label: 'Body contains' },
  ];
  const OPS: UiSelectItem[] = [
    { value: 'eq', label: 'equals' },
    { value: 'neq', label: 'not equals' },
    { value: 'contains', label: 'contains' },
    { value: 'exists', label: 'exists' },
  ];

  let kind = $state('status');
  let target = $state('');
  let operator = $state('eq');
  let expected = $state('');
  let seededExchangeId = '';
  let saving = $state(false);
  let errMsg = $state('');

  $effect(() => {
    if (exchange.id !== seededExchangeId) {
      seededExchangeId = exchange.id;
      kind = 'status';
      target = '';
      operator = 'eq';
      expected = String(exchange.statusCode || 200);
      errMsg = '';
    }
  });

  const needsTarget = $derived(kind === 'header' || kind === 'jsonPath');
  const needsExpected = $derived(kind === 'bodyContains' || operator !== 'exists');

  async function save() {
    if (saving) return;
    if (needsTarget && !target.trim()) {
      errMsg = 'Target header or JSON path is required.';
      return;
    }
    saving = true;
    errMsg = '';
    try {
      await httpApi.saveHTTPAssertion({
        id: '',
        requestId: '',
        kind,
        target: needsTarget ? target.trim() : '',
        operator: kind === 'bodyContains' ? 'contains' : operator,
        expected: needsExpected ? expected : '',
      });
      onLog('traffic', 'ok', `Saved assertion (${kind} ${operator} ${expected || 'exists'})`);
      onSaved();
    } catch (err) {
      errMsg = String(err);
    } finally {
      saving = false;
    }
  }
</script>

<form
  class="assert-bar"
  onsubmit={(e) => {
    e.preventDefault();
    void save();
  }}
>
  <span class="assert-lbl">Save assertion</span>
  <UiSelect compact ariaLabel="Assertion kind" items={KINDS} value={kind} onValueChange={(v) => (kind = v)} />
  {#if needsTarget}
    <input
      class="ui-input mono sm-in"
      aria-label="Assertion target"
      placeholder={kind === 'header' ? 'Content-Type' : 'data.ok'}
      bind:value={target}
    />
  {/if}
  {#if kind !== 'bodyContains'}
    <UiSelect
      compact
      ariaLabel="Assertion operator"
      items={OPS}
      value={operator}
      onValueChange={(v) => (operator = v)}
    />
  {/if}
  {#if needsExpected}
    <input
      class="ui-input mono sm-in flex-1"
      aria-label="Expected value"
      placeholder="Expected value"
      bind:value={expected}
    />
  {/if}
  <UiButton size="sm" type="submit" icon="check" disabled={saving} loading={saving}>Save</UiButton>
  <UiButton size="sm" variant="ghost" onclick={onCancel}>Cancel</UiButton>
  {#if errMsg}
    <span class="assert-err">{errMsg}</span>
  {/if}
</form>

<style>
  .assert-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .assert-lbl {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    min-width: 100px;
  }
  .assert-err {
    font-size: 0.7857rem;
    color: var(--red);
  }
</style>
