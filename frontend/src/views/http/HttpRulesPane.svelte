<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import type { HttpClientState } from './httpClientState.svelte';

  interface Props {
    client: HttpClientState;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { client, onLog }: Props = $props();

  const EXTRACT_SOURCES: UiSelectItem[] = [
    { value: 'json', label: 'JSON path' },
    { value: 'jsonpath', label: 'JSONPath ($[0])' },
    { value: 'header', label: 'Header' },
    { value: 'regex', label: 'Regex' },
  ];
  const ASSERT_KINDS: UiSelectItem[] = [
    { value: 'status', label: 'Status' },
    { value: 'header', label: 'Header' },
    { value: 'jsonPath', label: 'JSON path' },
    { value: 'bodyContains', label: 'Body contains' },
  ];
  const ASSERT_OPS: UiSelectItem[] = [
    { value: 'eq', label: 'equals' },
    { value: 'neq', label: 'not equals' },
    { value: 'contains', label: 'contains' },
    { value: 'exists', label: 'exists' },
  ];

  let extVar = $state('');
  let extSource = $state('json');
  let extExpr = $state('');
  let extSecret = $state(false);
  let savingExt = $state(false);

  let asrtKind = $state('status');
  let asrtTarget = $state('');
  let asrtOp = $state('eq');
  let asrtExpected = $state('200');
  let savingAsrt = $state(false);

  const needsTarget = $derived(asrtKind === 'header' || asrtKind === 'jsonPath');
  const needsExpected = $derived(asrtKind === 'bodyContains' || asrtOp !== 'exists');

  async function addExtractor() {
    if (!extVar.trim() || !extExpr.trim() || savingExt) return;
    savingExt = true;
    try {
      await httpApi.saveHTTPExtractor({
        id: '',
        requestId: client.selectedRequestId,
        targetVar: extVar.trim(),
        source: extSource,
        expression: extExpr.trim(),
        isSecret: extSecret,
      });
      extVar = '';
      extExpr = '';
      extSecret = false;
      await client.refreshRules();
      onLog('http', 'ok', 'Saved extractor rule');
    } catch (err) {
      client.errMsg = String(err);
    } finally {
      savingExt = false;
    }
  }

  async function deleteExtractor(id: string) {
    try {
      await httpApi.deleteHTTPExtractor(id);
      await client.refreshRules();
    } catch (err) {
      client.errMsg = String(err);
    }
  }

  async function addAssertion() {
    if (savingAsrt) return;
    if (needsTarget && !asrtTarget.trim()) return;
    if (needsExpected && !asrtExpected.trim()) return;
    savingAsrt = true;
    try {
      await httpApi.saveHTTPAssertion({
        id: '',
        requestId: client.selectedRequestId,
        kind: asrtKind,
        target: needsTarget ? asrtTarget.trim() : '',
        operator: asrtKind === 'bodyContains' ? 'contains' : asrtOp,
        expected: needsExpected ? asrtExpected : '',
      });
      asrtTarget = '';
      if (asrtKind !== 'status') asrtExpected = '';
      await client.refreshRules();
      onLog('http', 'ok', 'Saved assertion rule');
    } catch (err) {
      client.errMsg = String(err);
    } finally {
      savingAsrt = false;
    }
  }

  async function deleteAssertion(id: string) {
    try {
      await httpApi.deleteHTTPAssertion(id);
      await client.refreshRules();
    } catch (err) {
      client.errMsg = String(err);
    }
  }
</script>

<div class="rules-wrap">
  <div class="rules-scope muted">
    {client.selectedRequestId
      ? `Scoped to "${client.selectedRequestName || 'saved request'}"`
      : 'Global rules (save request to scope per-request)'}
  </div>

  <section class="rules-sec">
    <div class="sec-head">
      <span class="sec-title">Assertions ({client.assertions.length})</span>
      {#if client.resp}
        <UiButton size="sm" variant="ghost" icon="play" onclick={() => void client.evaluateCurrentResponse()}>
          Re-run
        </UiButton>
      {/if}
    </div>
    {#each client.assertions as a (a.id)}
      <div class="rule-row">
        <span class="mono rule-text">
          {a.kind}{a.target ? `(${a.target})` : ''}
          {a.operator}{a.expected ? ` "${a.expected}"` : ''}
        </span>
        <UiButton
          variant="icon"
          size="sm"
          icon="trash"
          ariaLabel="Delete assertion"
          onclick={() => void deleteAssertion(a.id)}
        />
      </div>
    {/each}
    <form
      class="rule-form"
      onsubmit={(e) => {
        e.preventDefault();
        void addAssertion();
      }}
    >
      <UiSelect
        compact
        ariaLabel="Assertion kind"
        items={ASSERT_KINDS}
        value={asrtKind}
        onValueChange={(v) => (asrtKind = v)}
      />
      {#if needsTarget}
        <input
          class="ui-input mono sm-in flex-1"
          aria-label="Assertion target"
          placeholder={asrtKind === 'header' ? 'Content-Type' : 'data.id'}
          bind:value={asrtTarget}
        />
      {/if}
      {#if asrtKind !== 'bodyContains'}
        <UiSelect
          compact
          ariaLabel="Assertion operator"
          items={ASSERT_OPS}
          value={asrtOp}
          onValueChange={(v) => (asrtOp = v)}
        />
      {/if}
      {#if needsExpected}
        <input
          class="ui-input mono sm-in flex-1"
          aria-label="Expected value"
          placeholder={asrtKind === 'status' ? '200' : 'Expected…'}
          bind:value={asrtExpected}
        />
      {/if}
      <UiButton size="sm" type="submit" icon="plus" disabled={savingAsrt}>Add</UiButton>
    </form>
  </section>

  <section class="rules-sec">
    <div class="sec-head">
      <span class="sec-title">Extractors ({client.extractors.length})</span>
    </div>
    {#each client.extractors as ex (ex.id)}
      <div class="rule-row">
        <span class="mono rule-text">
          {`{{${ex.targetVar}}}`} ← {ex.source}:{ex.expression}
          {#if ex.isSecret}<span class="muted"> (session-only)</span>{/if}
        </span>
        <UiButton
          variant="icon"
          size="sm"
          icon="trash"
          ariaLabel="Delete extractor"
          onclick={() => void deleteExtractor(ex.id)}
        />
      </div>
    {/each}
    <form
      class="rule-form"
      onsubmit={(e) => {
        e.preventDefault();
        void addExtractor();
      }}
    >
      <input class="ui-input mono sm-in var-in" aria-label="Target variable" placeholder="token" bind:value={extVar} />
      <UiSelect
        compact
        ariaLabel="Extractor source"
        items={EXTRACT_SOURCES}
        value={extSource}
        onValueChange={(v) => (extSource = v)}
      />
      <input
        class="ui-input mono sm-in flex-1"
        aria-label="Extractor expression"
        placeholder={extSource === 'header'
          ? 'X-Request-Id'
          : extSource === 'regex'
            ? '"token":"([^"]+)"'
            : extSource === 'jsonpath'
              ? '$.data.items[0].id'
              : 'data.access_token'}
        bind:value={extExpr}
      />
      <label class="sec-check">
        <input type="checkbox" bind:checked={extSecret} />
        <span>Secret</span>
      </label>
      <UiButton size="sm" type="submit" icon="plus" disabled={savingExt || !extVar.trim() || !extExpr.trim()}>
        Add
      </UiButton>
    </form>
  </section>
</div>

<style>
  .rules-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .rules-scope {
    font-size: 0.7857rem;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
  }
  .rules-sec {
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .sec-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .sec-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
  }
  .rule-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 3px 6px;
    border-radius: var(--radius-sm);
  }
  .rule-row:hover {
    background: var(--surface-2);
  }
  .rule-text {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .rule-form {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding-top: 2px;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    min-width: 90px;
  }
  .var-in {
    width: 110px;
    flex: none;
  }
  .sec-check {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    color: var(--text-2);
    cursor: pointer;
  }
</style>
