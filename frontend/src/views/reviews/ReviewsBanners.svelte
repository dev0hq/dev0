<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { scopeHintForProvider } from './reviewsHelpers';

  interface AccountError {
    accountId?: string;
    label?: string;
    message: string;
  }

  interface ScopeError {
    provider: string;
    message: string;
  }

  interface Props {
    activeBanner: 'scope' | 'accounts' | 'err' | 'ok' | null;
    scopeErr: ScopeError | null;
    accountErrors: AccountError[];
    errMsg: string;
    okMsg: string;
    loadingPRs: boolean;
    onDismissScopeErr: () => void;
    onOpenAccountForScopeError: () => void;
    onOpenAccountForError: (accountId?: string) => void;
    onRetry: () => void;
    onDismissAccountErrors: () => void;
    onDismissErr: () => void;
    onDismissOk: () => void;
  }

  let {
    activeBanner,
    scopeErr,
    accountErrors,
    errMsg,
    okMsg,
    loadingPRs,
    onDismissScopeErr,
    onOpenAccountForScopeError,
    onOpenAccountForError,
    onRetry,
    onDismissAccountErrors,
    onDismissErr,
    onDismissOk,
  }: Props = $props();

  let accountErrorsExpanded = $state(false);
</script>

{#if activeBanner === 'scope' && scopeErr}
  <div class="inline-banner err scope-banner" role="alert">
    <div class="scope-banner-body">
      <span class="scope-banner-title">Token scope insufficient (HTTP 403)</span>
      <span class="scope-banner-msg">{scopeErr.message}</span>
      <span class="scope-banner-hint">{scopeHintForProvider(scopeErr.provider)}</span>
    </div>
    <div class="row-gap-sm scope-banner-actions">
      <UiButton size="sm" icon="key" onclick={onOpenAccountForScopeError}>Update access token</UiButton>
      <UiButton size="sm" variant="ghost" onclick={onDismissScopeErr}>Dismiss</UiButton>
    </div>
  </div>
{:else if activeBanner === 'accounts' && accountErrors.length > 0}
  {@const firstErr = accountErrors[0]}
  <div class="inline-banner err scope-banner" role="alert">
    <div class="scope-banner-body">
      <span class="scope-banner-title">
        {accountErrors.length === 1
          ? 'Account fetch failed'
          : `${accountErrors.length} accounts failed to fetch`}
      </span>
      <div class="acct-err-row">
        <span class="scope-banner-msg">
          {#if firstErr.label}<strong>{firstErr.label}:</strong>
          {/if}{firstErr.message}
        </span>
        <UiButton size="sm" variant="ghost" icon="key" onclick={() => onOpenAccountForError(firstErr.accountId)}>
          Edit account
        </UiButton>
      </div>
      {#if accountErrors.length > 1 && accountErrorsExpanded}
        {#each accountErrors.slice(1) as ae, i (`${ae.accountId || ae.label || 'err'}-${i}`)}
          <div class="acct-err-row">
            <span class="scope-banner-msg">
              {#if ae.label}<strong>{ae.label}:</strong>
              {/if}{ae.message}
            </span>
            <UiButton size="sm" variant="ghost" icon="key" onclick={() => onOpenAccountForError(ae.accountId)}>
              Edit account
            </UiButton>
          </div>
        {/each}
      {/if}
    </div>
    <div class="row-gap-sm scope-banner-actions">
      {#if accountErrors.length > 1}
        <UiButton size="sm" variant="ghost" onclick={() => (accountErrorsExpanded = !accountErrorsExpanded)}>
          {accountErrorsExpanded ? 'Hide details' : `+${accountErrors.length - 1} more`}
        </UiButton>
      {/if}
      <UiButton size="sm" icon="refresh" loading={loadingPRs} disabled={loadingPRs} onclick={onRetry}>
        Retry
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        onclick={() => {
          accountErrorsExpanded = false;
          onDismissAccountErrors();
        }}
      >
        Dismiss
      </UiButton>
    </div>
  </div>
{:else if activeBanner === 'err'}
  <div class="inline-banner err" role="alert">
    <span class="truncate">{errMsg}</span>
    <div class="row-gap-sm scope-banner-actions">
      <UiButton size="sm" variant="ghost" icon="refresh" onclick={onRetry}>Retry</UiButton>
      <UiButton size="sm" variant="ghost" icon="key" onclick={() => onOpenAccountForError()}>Edit account</UiButton>
      <UiButton size="sm" variant="ghost" onclick={onDismissErr}>Dismiss</UiButton>
    </div>
  </div>
{:else if activeBanner === 'ok'}
  <div class="inline-banner ok" role="status">
    <span class="truncate">{okMsg}</span>
    <UiButton size="sm" variant="ghost" onclick={onDismissOk}>Dismiss</UiButton>
  </div>
{/if}

<style>
  .scope-banner {
    align-items: flex-start;
    gap: 12px;
  }
  .scope-banner-body {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .scope-banner-title {
    font-weight: 600;
    font-size: 0.8571rem;
  }
  .scope-banner-msg {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .scope-banner-hint {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .scope-banner-actions {
    flex: none;
  }
  .acct-err-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
</style>
