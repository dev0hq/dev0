<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { httpApi, type HTTPResponseWithTimings } from '../../modules/http/api';
  import type { ResponseExtractorRule } from '../../lib/types';

  interface Props {
    resp: HTTPResponseWithTimings;
    rules: ResponseExtractorRule[];
    onRulesChange: (next: ResponseExtractorRule[]) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
  }

  let { resp, rules, onRulesChange, onSafeCopy }: Props = $props();

  const SOURCE_OPTIONS: UiSelectItem[] = [
    { value: 'jsonpath', label: 'jsonpath' },
    { value: 'header', label: 'header' },
    { value: 'regex', label: 'regex' },
  ];

  let results = $state.raw<Record<string, string> | null>(null);
  let busy = $state(false);
  let errMsg = $state('');
  let savedVarKey = $state('');

  const resultEntries = $derived(results ? Object.entries(results) : []);

  function addRule(preset?: ResponseExtractorRule) {
    const next = preset ?? { varName: '', source: 'jsonpath', expression: '$.id' };
    onRulesChange([...rules, next]);
  }

  function updateRule(idx: number, patch: Partial<ResponseExtractorRule>) {
    onRulesChange(rules.map((r, i) => (i === idx ? { ...r, ...patch } : r)));
  }

  function removeRule(idx: number) {
    onRulesChange(rules.filter((_, i) => i !== idx));
  }

  function placeholderFor(source: string): string {
    if (source === 'header') return 'x-request-id';
    if (source === 'regex') return '"id":\\s*"([^"]+)"';
    return '$.data.items[0].id';
  }

  async function runExtractors() {
    const valid = rules.filter((r) => r.varName.trim() && r.expression.trim());
    if (valid.length === 0) {
      errMsg = 'Add at least one rule with a variable name and expression.';
      return;
    }
    busy = true;
    errMsg = '';
    savedVarKey = '';
    try {
      results = await httpApi.extractHTTPResponseVars(resp.status, resp.headers ?? {}, resp.body ?? '', valid);
    } catch (err) {
      results = null;
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function saveToSession(key: string, value: string) {
    try {
      await httpApi.setSessionVar(key, value);
      savedVarKey = key;
    } catch (err) {
      errMsg = String(err);
    }
  }
</script>

<div class="ext-wrap">
  <div class="ext-bar">
    <span class="ext-title">Variable extractors</span>
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" icon="plus" onclick={() => addRule()}>Add rule</UiButton>
      <UiButton size="sm" variant="primary" icon="play" loading={busy} disabled={busy} onclick={runExtractors}>
        Test against response
      </UiButton>
    </div>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  {#if rules.length === 0}
    <UiEmptyState
      centered
      icon="sliders"
      title="No extractor rules"
      description="Extract values from the last response using jsonpath, header, or regex rules."
    />
    <div class="preset-row">
      <UiButton
        size="sm"
        variant="ghost"
        onclick={() => addRule({ varName: 'id', source: 'jsonpath', expression: '$.data.id' })}
      >
        + JSONPath example
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        onclick={() => addRule({ varName: 'requestId', source: 'header', expression: 'x-request-id' })}
      >
        + Header example
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        onclick={() => addRule({ varName: 'token', source: 'regex', expression: '"token":"([^"]+)"' })}
      >
        + Regex example
      </UiButton>
    </div>
  {:else}
    <div class="rules-list">
      {#each rules as rule, idx (idx)}
        <div class="rule-row">
          <input
            class="ui-input mono sm-in var-in"
            aria-label={`Extractor variable name ${idx + 1}`}
            placeholder="varName"
            value={rule.varName}
            oninput={(e) => updateRule(idx, { varName: (e.currentTarget as HTMLInputElement).value })}
          />
          <UiSelect
            compact
            mono
            ariaLabel={`Extractor source ${idx + 1}`}
            items={SOURCE_OPTIONS}
            value={rule.source}
            onValueChange={(v) => updateRule(idx, { source: v })}
          />
          <input
            class="ui-input mono sm-in flex-1"
            aria-label={`Extractor expression ${idx + 1}`}
            placeholder={placeholderFor(rule.source)}
            value={rule.expression}
            oninput={(e) => updateRule(idx, { expression: (e.currentTarget as HTMLInputElement).value })}
            onkeydown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                void runExtractors();
              }
            }}
          />
          <UiButton
            variant="icon"
            size="sm"
            icon="trash"
            title="Remove rule"
            ariaLabel={`Remove extractor rule ${idx + 1}`}
            onclick={() => removeRule(idx)}
          />
        </div>
      {/each}
    </div>
  {/if}

  {#if results !== null}
    <div class="ext-results">
      <div class="res-head">
        <span>Extracted values</span>
        <span class="mono muted">{resultEntries.length}</span>
      </div>
      {#if resultEntries.length === 0}
        <div class="muted empty-res">No rules matched the current response.</div>
      {:else}
        {#each resultEntries as [k, v] (k)}
          <div class="res-row">
            <span class="mono res-var">{`{{${k}}}`}</span>
            <span class="mono res-val" title={v}>{v}</span>
            <UiButton
              size="sm"
              variant="ghost"
              icon="copy"
              ariaLabel={`Copy ${k}`}
              onclick={() => onSafeCopy(v, `Copied ${k}`)}
            >
              Copy
            </UiButton>
            <UiButton size="sm" variant="ghost" onclick={() => void saveToSession(k, v)}>
              {savedVarKey === k ? 'Saved' : 'Use var'}
            </UiButton>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</div>

<style>
  .ext-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .ext-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .ext-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .preset-row {
    display: flex;
    justify-content: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 0 12px 16px;
  }
  .rules-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
  }
  .rule-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .var-in {
    width: 120px;
    flex: none;
  }
  .ext-results {
    display: flex;
    flex-direction: column;
  }
  .res-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .empty-res {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .res-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .res-var {
    color: var(--accent);
    flex: none;
  }
  .res-val {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
