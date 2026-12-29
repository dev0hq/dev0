<script lang="ts">
  import {
    UiButton,
    UiDialog,
    UiDropdownMenu,
    UiFormField,
    UiSelect,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import { invalidateCache } from '../../lib/ttlCache';
  import type { GitAccount } from '../../lib/types';
  import { reviewsApi, type GitAccountTestResult } from '../../modules/reviews/api';
  import {
    baseUrlPlaceholderForProvider,
    defaultBaseUrlForProvider,
    isAllowedGitBaseURL,
    patPlaceholderForProvider,
    providerLabel,
    scopeHintForProvider,
  } from './reviewsHelpers';

  interface Props {
    open: boolean;
    accounts: GitAccount[];
    providers: string[];
    loadingAccounts: boolean;
    onClose: () => void;
    onSaved: () => Promise<void> | void;
    onRequestRemove: (a: GitAccount) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, accounts, providers, loadingAccounts, onClose, onSaved, onRequestRemove, onLog }: Props = $props();

  let formOpen = $state(false);
  let editingAcctId = $state('');
  let provider = $state<string>('github');
  let label = $state('');
  let baseUrl = $state('https://api.github.com');
  let pat = $state('');
  let showPAT = $state(false);
  let formErr = $state('');
  let testingForm = $state(false);
  let formTestResult = $state.raw<GitAccountTestResult | null>(null);
  let rowTestingId = $state('');
  let rowTestResults = $state<Record<string, GitAccountTestResult>>({});
  let labelInputEl: HTMLInputElement | undefined = $state();

  const providerSelectItems = $derived<UiSelectItem[]>(
    providers.map((p) => ({
      value: p,
      label: providerLabel(p),
    })),
  );

  export function resetForm() {
    editingAcctId = '';
    provider = 'github';
    label = '';
    baseUrl = 'https://api.github.com';
    pat = '';
    formErr = '';
    formTestResult = null;
  }

  export function prepareOpen(forceOpenForm?: boolean) {
    const empty = forceOpenForm ?? accounts.length === 0;
    formOpen = empty;
    if (empty) {
      queueMicrotask(() => labelInputEl?.focus());
    }
  }

  export function startEditAccount(a: GitAccount) {
    editingAcctId = a.id;
    provider = a.provider || 'github';
    label = a.label;
    baseUrl = a.baseUrl;
    pat = '';
    formErr = '';
    formTestResult = null;
    formOpen = true;
    queueMicrotask(() => labelInputEl?.focus());
  }

  export function getEditingAcctId(): string {
    return editingAcctId;
  }

  function accountMenuItems(a: GitAccount): UiMenuItem[] {
    return [
      { id: 'test', label: 'Test connection', icon: 'refresh', onSelect: () => void testSavedAccount(a) },
      { id: 'edit', label: 'Edit / rotate access token', icon: 'edit', onSelect: () => startEditAccount(a) },
      { id: 'sep', kind: 'separator' },
      { id: 'remove', label: 'Remove account', icon: 'trash', danger: true, onSelect: () => onRequestRemove(a) },
    ];
  }

  function formatTestSuccess(res: GitAccountTestResult): string {
    const who = res.username ? `Connected as @${res.username}` : 'Connection OK';
    const count = `${res.openCount} open ${res.openCount === 1 ? 'PR/MR' : 'PRs/MRs'}`;
    return `${who} · ${count}`;
  }

  async function testSavedAccount(a: GitAccount) {
    if (rowTestingId) return;
    rowTestingId = a.id;
    try {
      const res = await reviewsApi.testGitAccount(a, '');
      rowTestResults = { ...rowTestResults, [a.id]: res };
      onLog(
        'reviews',
        res.ok ? 'ok' : 'err',
        res.ok ? `${a.label}: ${formatTestSuccess(res)}` : `${a.label}: ${res.error}`,
      );
    } catch (err) {
      rowTestResults = { ...rowTestResults, [a.id]: { ok: false, openCount: 0, error: String(err) } };
    } finally {
      rowTestingId = '';
    }
  }

  async function testFormConnection() {
    formErr = '';
    formTestResult = null;
    const cleanURL = baseUrl.trim();
    const token = pat.trim();
    if (!editingAcctId && !token) {
      formErr = 'Enter an access token to test.';
      return;
    }
    if (!isAllowedGitBaseURL(cleanURL)) {
      formErr = 'Base URL must use https:// (http:// is allowed only for 127.0.0.1, ::1, or localhost).';
      return;
    }
    testingForm = true;
    try {
      const res = await reviewsApi.testGitAccount(
        { id: editingAcctId || '', provider, label: label.trim() || provider, baseUrl: cleanURL, enabled: true },
        token,
      );
      formTestResult = res;
      if (!res.ok) formErr = res.error || 'Connection test failed.';
    } catch (err) {
      formTestResult = { ok: false, openCount: 0, error: String(err) };
      formErr = String(err);
    } finally {
      testingForm = false;
    }
  }

  async function saveAccount() {
    formErr = '';
    const cleanLabel = label.trim();
    const cleanURL = baseUrl.trim();
    const token = pat.trim();
    if (!cleanLabel) {
      formErr = 'Enter an account label.';
      return;
    }
    if (!editingAcctId && !token) {
      formErr = 'Enter a read-only access token.';
      return;
    }
    if (!isAllowedGitBaseURL(cleanURL)) {
      formErr = 'Base URL must use https:// (http:// is allowed only for 127.0.0.1, ::1, or localhost).';
      return;
    }
    try {
      await reviewsApi.saveGitAccount(
        { id: editingAcctId || '', provider, label: cleanLabel, baseUrl: cleanURL, enabled: true },
        token,
      );
      invalidateCache('reviews:accounts');
      onLog(
        'reviews',
        'ok',
        editingAcctId
          ? `updated ${provider} account "${cleanLabel}"${token ? ' (access token rotated)' : ''}`
          : `connected ${provider} access token via OS keyring`,
      );
      resetForm();
      formOpen = false;
      await onSaved();
    } catch (err) {
      formErr = String(err);
    } finally {
      pat = '';
    }
  }
</script>

<UiDialog
  {open}
  onClose={() => {
    formErr = '';
    onClose();
  }}
  title="Accounts"
  description="Access tokens stored strictly in OS keyring."
  width="560px"
>
  <div class="stack">
    <div class="row-between">
      <span class="acct-count">{accounts.length} connected</span>
      {#if accounts.length > 0}
        <UiButton
          size="sm"
          icon={formOpen ? 'close' : 'plus'}
          onclick={() => {
            if (formOpen && editingAcctId) resetForm();
            formOpen = !formOpen;
          }}
        >
          {formOpen ? 'Hide form' : 'Add account'}
        </UiButton>
      {/if}
    </div>

    {#if loadingAccounts && accounts.length === 0}
      <div class="stack-sm">
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      </div>
    {:else if accounts.length > 0}
      <div class="acct-list">
        {#each accounts as a (a.id)}
          {const rowRes = $derived(rowTestResults[a.id])}
          <div class="list-row">
            <div class="list-row-main">
              <span class="list-row-title">{a.label}</span>
              <span class="list-row-sub mono">{a.provider} · {a.baseUrl}</span>
              {#if rowRes}
                <span class={['test-status', { ok: Boolean(rowRes.ok), err: Boolean(!rowRes.ok) }]}>
                  {rowRes.ok ? formatTestSuccess(rowRes) : rowRes.error || 'Connection failed'}
                </span>
              {/if}
            </div>
            <div class="row-gap-sm">
              <UiButton
                size="sm"
                variant="ghost"
                loading={rowTestingId === a.id}
                disabled={Boolean(rowTestingId)}
                onclick={() => void testSavedAccount(a)}
              >
                Test
              </UiButton>
              <UiButton size="sm" variant="ghost" onclick={() => startEditAccount(a)}>Edit</UiButton>
              <UiDropdownMenu
                align="end"
                triggerClass="btn-icon sm"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                ariaLabel="Actions for {a.label}"
                items={accountMenuItems(a)}
              />
            </div>
          </div>
        {/each}
      </div>
    {/if}

    {#if formOpen || accounts.length === 0}
      <form
        class={['stack', { 'form-divider': Boolean(accounts.length > 0) }]}
        onsubmit={(e) => {
          e.preventDefault();
          void saveAccount();
        }}
      >
        <div class="row-between">
          <span class="form-title">{editingAcctId ? 'Edit account / rotate access token' : 'Connect Git account'}</span>
          {#if editingAcctId}
            <UiButton size="sm" variant="ghost" onclick={resetForm}>Cancel edit</UiButton>
          {/if}
        </div>
        <div class="form-grid-2">
          <UiFormField label="Provider" forId="reviews-acct-provider">
            <UiSelect
              id="reviews-acct-provider"
              fullWidth
              ariaLabel="Git provider"
              items={providerSelectItems}
              value={provider}
              onValueChange={(next) => {
                provider = next;
                formTestResult = null;
                if (!editingAcctId) {
                  baseUrl = defaultBaseUrlForProvider(provider);
                }
              }}
            />
          </UiFormField>
          <UiFormField label="Account label" forId="reviews-acct-label">
            <input
              id="reviews-acct-label"
              class="ui-input w-full"
              bind:this={labelInputEl}
              placeholder="Work GitLab"
              bind:value={label}
            />
          </UiFormField>
        </div>
        <UiFormField label="Base URL" forId="reviews-acct-url">
          <input
            id="reviews-acct-url"
            class="ui-input mono w-full"
            placeholder={baseUrlPlaceholderForProvider(provider)}
            bind:value={baseUrl}
          />
        </UiFormField>
        <UiFormField
          label="Access token"
          forId="reviews-acct-pat"
          hint={scopeHintForProvider(provider)}
          error={formErr || undefined}
        >
          <div class="row-gap-sm">
            <input
              id="reviews-acct-pat"
              class="ui-input mono flex-1"
              type={showPAT ? 'text' : 'password'}
              autocomplete="new-password"
              placeholder={editingAcctId
                ? 'Leave blank to keep current access token'
                : patPlaceholderForProvider(provider)}
              bind:value={pat}
            />
            <UiButton size="sm" onclick={() => (showPAT = !showPAT)}>
              {showPAT ? 'Hide' : 'Show'}
            </UiButton>
          </div>
        </UiFormField>
        <div class="form-actions">
          {#if formTestResult?.ok}
            <span class="test-status ok flex-1">{formatTestSuccess(formTestResult)}</span>
          {/if}
          <UiButton
            type="button"
            icon="refresh"
            loading={testingForm}
            disabled={testingForm}
            onclick={() => void testFormConnection()}
          >
            Test connection
          </UiButton>
          <UiButton type="submit" variant="primary" disabled={testingForm}>
            {editingAcctId ? 'Save account' : 'Add account'}
          </UiButton>
        </div>
      </form>
    {/if}
  </div>
</UiDialog>

<style>
  .row-skel {
    height: 40px;
    width: 100%;
  }
  .acct-count {
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .acct-list {
    border-top: 1px solid var(--border);
  }
  .form-divider {
    padding-top: 12px;
    border-top: 1px solid var(--border);
  }
  .form-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .test-status {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .test-status.ok {
    color: var(--teal);
  }
  .test-status.err {
    color: var(--red);
  }
</style>
