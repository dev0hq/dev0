<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState, UiFormField, UiTabs, type UiTabItem } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import type { WebhookForwardRule } from '../../lib/types';
  import { headersToText, parseHeaders } from './httpHelpers';

  interface Props {
    open: boolean;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, onClose, onLog }: Props = $props();

  let tab = $state<'mock' | 'rules'>('mock');
  let mockStatus = $state(200);
  let mockDelayMs = $state(0);
  let mockHeadersText = $state('');
  let mockBody = $state('');
  let mockHmacHeader = $state('X-Hub-Signature-256');
  let mockHmacSecret = $state('');
  let fwdRules = $state.raw<WebhookForwardRule[]>([]);
  let ruleName = $state('');
  let rulePrefix = $state('/webhooks');
  let ruleHeaderName = $state('');
  let ruleHeaderVal = $state('');
  let ruleTarget = $state('http://127.0.0.1:8080/webhook');
  let busy = $state(false);
  let errMsg = $state('');
  let prevOpen = false;

  const tabs = $derived<UiTabItem[]>([
    { id: 'mock', label: 'Mock & HMAC' },
    { id: 'rules', label: 'Forward Rules', count: fwdRules.length || undefined },
  ]);

  async function loadAll() {
    busy = true;
    errMsg = '';
    try {
      const [mock, rules] = await Promise.all([httpApi.getWebhookMock(), httpApi.listWebhookForwardRules()]);
      mockStatus = mock.status || 200;
      mockDelayMs = mock.delayMs ?? 0;
      mockHeadersText = headersToText(mock.headers);
      mockBody = mock.body ?? '';
      mockHmacHeader = mock.hmacHeader || 'X-Hub-Signature-256';
      mockHmacSecret = '';
      fwdRules = rules;
    } catch (err) {
      errMsg = String(err);
      onLog('webhooks', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  $effect(() => {
    if (open && !prevOpen) {
      void loadAll();
    }
    prevOpen = open;
  });

  async function saveMock() {
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.setWebhookMock({
        status: Number(mockStatus) || 200,
        delayMs: Math.max(0, Math.min(10000, Number(mockDelayMs) || 0)),
        headers: parseHeaders(mockHeadersText),
        body: mockBody,
        hmacHeader: mockHmacHeader.trim(),
        hmacSecret: mockHmacSecret,
      });
      onLog('webhooks', 'ok', 'Updated webhook mock & HMAC settings');
      onClose();
    } catch (err) {
      errMsg = String(err);
      onLog('webhooks', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function addRule() {
    if (!ruleName.trim() || !ruleTarget.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.saveWebhookForwardRule({
        id: '',
        name: ruleName.trim(),
        pathPrefix: rulePrefix.trim(),
        headerName: ruleHeaderName.trim(),
        headerValue: ruleHeaderVal.trim(),
        targetUrl: ruleTarget.trim(),
        enabled: true,
      });
      ruleName = '';
      ruleHeaderName = '';
      ruleHeaderVal = '';
      fwdRules = await httpApi.listWebhookForwardRules();
      onLog('webhooks', 'ok', 'Saved webhook forward rule');
    } catch (err) {
      errMsg = String(err);
      onLog('webhooks', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function toggleRule(rule: WebhookForwardRule) {
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.saveWebhookForwardRule({ ...rule, enabled: !rule.enabled });
      fwdRules = await httpApi.listWebhookForwardRules();
    } catch (err) {
      errMsg = String(err);
      onLog('webhooks', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function deleteRule(id: string) {
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.deleteWebhookForwardRule(id);
      fwdRules = await httpApi.listWebhookForwardRules();
    } catch (err) {
      errMsg = String(err);
      onLog('webhooks', 'err', errMsg);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Webhook Mock, HMAC & Forward Rules" width="660px">
  <div class="wh-dlg-stack">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Webhook settings tabs"
      items={tabs}
      value={tab}
      onValueChange={(v) => (tab = v as 'mock' | 'rules')}
    />

    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}

    {#if tab === 'mock'}
      <div class="form-grid-2">
        <UiFormField label="Response status" forId="wh-mock-status">
          <input id="wh-mock-status" class="ui-input mono" type="number" min="100" max="599" bind:value={mockStatus} />
        </UiFormField>
        <UiFormField label="Delay (ms)" forId="wh-mock-delay">
          <input id="wh-mock-delay" class="ui-input mono" type="number" min="0" max="10000" bind:value={mockDelayMs} />
        </UiFormField>
        <UiFormField label="HMAC signature header" forId="wh-hmac-hdr">
          <input id="wh-hmac-hdr" class="ui-input mono" placeholder="X-Hub-Signature-256" bind:value={mockHmacHeader} />
        </UiFormField>
        <UiFormField label="HMAC-SHA256 secret" forId="wh-hmac-sec">
          <input
            id="wh-hmac-sec"
            class="ui-input mono"
            type="password"
            placeholder="Leave blank to disable verification"
            bind:value={mockHmacSecret}
          />
        </UiFormField>
      </div>
      <UiFormField label="Response headers (Key: Value per line)" forId="wh-mock-hdrs">
        <textarea id="wh-mock-hdrs" class="ui-textarea mono small-ta" rows="3" bind:value={mockHeadersText}></textarea>
      </UiFormField>
      <UiFormField label="Response body" forId="wh-mock-body">
        <textarea
          id="wh-mock-body"
          class="ui-textarea mono small-ta"
          rows="4"
          placeholder={'{"ok":true}'}
          bind:value={mockBody}></textarea>
      </UiFormField>
      <div class="dlg-actions">
        <UiButton size="sm" variant="ghost" onclick={onClose}>Cancel</UiButton>
        <UiButton size="sm" variant="primary" disabled={busy} onclick={saveMock}>Save mock</UiButton>
      </div>
    {:else}
      <form
        class="rule-form"
        onsubmit={(e) => {
          e.preventDefault();
          void addRule();
        }}
      >
        <div class="form-grid-2">
          <input class="ui-input" placeholder="Rule name (e.g. Stripe local)" bind:value={ruleName} />
          <input class="ui-input mono" placeholder="Path prefix (e.g. /webhooks)" bind:value={rulePrefix} />
          <input class="ui-input mono" placeholder="Header name (optional)" bind:value={ruleHeaderName} />
          <input class="ui-input mono" placeholder="Header value (optional)" bind:value={ruleHeaderVal} />
        </div>
        <div class="row-gap-sm">
          <input
            class="ui-input mono flex-1"
            placeholder="Local target URL (http://127.0.0.1:8080/hook or https://app.test/hook)"
            bind:value={ruleTarget}
          />
          <UiButton size="sm" variant="primary" type="submit" disabled={busy || !ruleName.trim() || !ruleTarget.trim()}>
            Add rule
          </UiButton>
        </div>
      </form>
      {#if fwdRules.length === 0}
        <UiEmptyState
          icon="zap"
          title="No forward rules"
          description="Auto-forward matching inbound webhooks to local loopback or .test URLs."
        />
      {:else}
        <div class="rule-list">
          {#each fwdRules as r (r.id)}
            <div class="rule-row">
              <div class="rule-meta min-w-0">
                <div class="rule-name">{r.name}</div>
                <div class="mono muted rule-sub truncate">
                  {r.pathPrefix || '/'} → {r.targetUrl}{r.headerName ? ` · ${r.headerName}` : ''}
                </div>
              </div>
              <UiButton
                size="sm"
                variant={r.enabled ? 'default' : 'ghost'}
                disabled={busy}
                onclick={() => toggleRule(r)}
              >
                {r.enabled ? 'Enabled' : 'Paused'}
              </UiButton>
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                disabled={busy}
                ariaLabel={`Delete rule ${r.name}`}
                onclick={() => deleteRule(r.id)}
              />
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</UiDialog>

<style>
  .wh-dlg-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .small-ta {
    width: 100%;
    font-size: 0.8571rem;
    resize: vertical;
  }
  .dlg-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  .rule-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rule-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
  }
  .rule-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .rule-meta {
    flex: 1;
  }
  .rule-name {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .rule-sub {
    font-size: 0.7857rem;
  }
</style>
