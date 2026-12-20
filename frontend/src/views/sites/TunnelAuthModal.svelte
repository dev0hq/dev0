<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiAlertDialog, UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';

  export interface TunnelStartPayload {
    provider: string;
    subdomain: string;
    domain: string;
  }

  interface Props {
    open: boolean;
    providers?: string[];
    initialProvider?: string;
    siteDomain?: string;
    onClose: () => void;
    onHasToken: (provider: string) => Promise<boolean>;
    onSaveToken: (provider: string, token: string) => Promise<void>;
    onDeleteToken: (provider: string) => Promise<void>;
    onStartTunnel?: (payload: TunnelStartPayload) => Promise<void>;
    onLog?: (source: string, level: string, message: string) => void;
  }

  const DEFAULT_PROVIDERS = ['cloudflared', 'ngrok', 'zrok', 'localtunnel'];
  const SUBDOMAIN_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
  const DOMAIN_RE = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

  const TOKEN_ENV_HINT: Record<string, string> = {
    cloudflared: 'Passed via TUNNEL_TOKEN env var',
    ngrok: 'Passed via NGROK_AUTHTOKEN env var',
    zrok: 'Passed via ZROK_ENABLE_TOKEN env var',
    localtunnel: 'Passed via LOCALTUNNEL_AUTH_TOKEN env var',
  };

  let {
    open,
    providers = DEFAULT_PROVIDERS,
    initialProvider = 'cloudflared',
    siteDomain = '',
    onClose,
    onHasToken,
    onSaveToken,
    onDeleteToken,
    onStartTunnel,
    onLog,
  }: Props = $props();

  let provider = $state('');
  let tokenInput = $state('');
  let subdomain = $state('');
  let customDomain = $state('');
  let hasStoredToken = $state(false);
  let busyOp = $state('');
  let errorMsg = $state('');
  let confirmDelete = $state(false);

  const effectiveProvider = $derived(
    provider || (providers.includes(initialProvider) ? initialProvider : (providers[0] ?? 'cloudflared')),
  );
  const providerItems = $derived.by((): UiSelectItem[] => providers.map((p) => ({ value: p, label: p })));
  const cleanSubdomain = $derived(subdomain.trim().toLowerCase());
  const cleanDomain = $derived(customDomain.trim().toLowerCase());
  const subdomainError = $derived(
    cleanSubdomain && !SUBDOMAIN_RE.test(cleanSubdomain)
      ? 'Use lowercase letters, digits, and hyphens (no leading or trailing hyphen).'
      : undefined,
  );
  const domainError = $derived(
    cleanDomain && !DOMAIN_RE.test(cleanDomain) ? 'Enter a valid hostname (for example, demo.example.com).' : undefined,
  );
  const isBusy = $derived(busyOp !== '');
  const envHint = $derived(TOKEN_ENV_HINT[effectiveProvider] ?? 'Passed strictly via environment variable');

  let tokenCheckSeq = 0;

  async function refreshTokenState(target: string) {
    const seq = ++tokenCheckSeq;
    try {
      const stored = await onHasToken(target);
      if (seq !== tokenCheckSeq || !open) return;
      hasStoredToken = stored;
    } catch (err) {
      if (seq !== tokenCheckSeq || !open) return;
      hasStoredToken = false;
      errorMsg = String(err);
    }
  }

  $effect(() => {
    if (open) {
      void refreshTokenState(effectiveProvider);
    } else {
      tokenCheckSeq++;
      tokenInput = '';
      errorMsg = '';
      confirmDelete = false;
    }
  });

  function handleProviderChange(next: string) {
    provider = next;
    tokenInput = '';
    errorMsg = '';
  }

  function handleClose() {
    if (isBusy) return;
    tokenInput = '';
    errorMsg = '';
    onClose();
  }

  async function handleSaveToken() {
    const raw = tokenInput.trim();
    if (!raw) return;
    errorMsg = '';
    busyOp = 'save';
    try {
      await onSaveToken(effectiveProvider, raw);
      tokenInput = '';
      hasStoredToken = true;
      onLog?.('share', 'ok', `Saved auth token for ${effectiveProvider}`);
    } catch (err) {
      errorMsg = String(err);
      onLog?.('share', 'err', `Failed to save token for ${effectiveProvider}`);
    } finally {
      busyOp = '';
    }
  }

  async function handleConfirmDeleteToken() {
    confirmDelete = false;
    errorMsg = '';
    busyOp = 'delete';
    try {
      await onDeleteToken(effectiveProvider);
      hasStoredToken = false;
      onLog?.('share', 'info', `Removed auth token for ${effectiveProvider}`);
    } catch (err) {
      errorMsg = String(err);
    } finally {
      busyOp = '';
    }
  }

  async function handleStart() {
    if (!onStartTunnel || subdomainError || domainError) return;
    errorMsg = '';
    busyOp = 'start';
    try {
      await onStartTunnel({
        provider: effectiveProvider,
        subdomain: cleanSubdomain,
        domain: cleanDomain,
      });
      tokenInput = '';
      onClose();
    } catch (err) {
      errorMsg = String(err);
    } finally {
      busyOp = '';
    }
  }
</script>

<UiDialog
  {open}
  onClose={handleClose}
  title="Tunnel authentication & named URL"
  description={siteDomain
    ? `Configure provider credentials for ${siteDomain}.`
    : 'Manage tunnel auth tokens stored in Windows Credential Manager.'}
  level="dialog"
  width="480px"
  padding="20px"
  dismissible={!isBusy}
>
  <div class="ta-stack">
    {#if errorMsg}
      <div class="ta-error mono" role="alert">{errorMsg}</div>
    {/if}

    <UiFormField label="Tunnel provider" forId="ta-provider">
      <UiSelect
        id="ta-provider"
        items={providerItems}
        value={effectiveProvider}
        disabled={isBusy}
        fullWidth
        onValueChange={handleProviderChange}
      />
    </UiFormField>

    <div class="ta-status-row">
      <div class="row-gap-sm">
        <Icon name="shield" size={14} />
        <span class="ta-status-text">
          {hasStoredToken ? 'Auth token stored in Credential Manager' : 'No auth token saved'}
        </span>
      </div>
      {#if hasStoredToken}
        <UiButton
          size="sm"
          variant="danger"
          icon="trash"
          loading={busyOp === 'delete'}
          disabled={isBusy}
          onclick={() => (confirmDelete = true)}
        >
          Remove
        </UiButton>
      {/if}
    </div>

    <UiFormField
      label="Auth token"
      forId="ta-token"
      hint="{envHint}. Never passed on the command line or returned to the UI."
    >
      <div class="row-wrap ta-token-row">
        <input
          id="ta-token"
          class="ui-input mono ta-grow"
          type="password"
          autocomplete="off"
          placeholder={hasStoredToken ? 'Enter new token to replace' : 'Paste provider token'}
          disabled={isBusy}
          bind:value={tokenInput}
        />
        <UiButton
          size="sm"
          variant="primary"
          icon="key"
          loading={busyOp === 'save'}
          disabled={isBusy || !tokenInput.trim()}
          onclick={() => void handleSaveToken()}
        >
          Save token
        </UiButton>
      </div>
    </UiFormField>

    {#if onStartTunnel}
      <div class="ta-divider"></div>

      <div class="form-grid-2">
        <UiFormField label="Subdomain (optional)" forId="ta-subdomain" error={subdomainError}>
          <input
            id="ta-subdomain"
            class="ui-input mono"
            type="text"
            placeholder="my-demo"
            disabled={isBusy}
            aria-invalid={subdomainError !== undefined}
            bind:value={subdomain}
          />
        </UiFormField>
        <UiFormField label="Custom domain (optional)" forId="ta-domain" error={domainError}>
          <input
            id="ta-domain"
            class="ui-input mono"
            type="text"
            placeholder="demo.example.com"
            disabled={isBusy}
            aria-invalid={domainError !== undefined}
            bind:value={customDomain}
          />
        </UiFormField>
      </div>
    {/if}

    <div class="form-actions">
      <UiButton disabled={isBusy} onclick={handleClose}>Close</UiButton>
      {#if onStartTunnel}
        <UiButton
          variant="primary"
          icon="play"
          loading={busyOp === 'start'}
          disabled={isBusy || subdomainError !== undefined || domainError !== undefined}
          onclick={() => void handleStart()}
        >
          Start tunnel
        </UiButton>
      {/if}
    </div>
  </div>
</UiDialog>

<UiAlertDialog
  open={confirmDelete}
  title="Remove saved token?"
  description="This deletes the stored {effectiveProvider} auth token from Windows Credential Manager."
  dismissible={!isBusy}
  onClose={() => (confirmDelete = false)}
>
  {#snippet actions()}
    <UiButton onclick={() => (confirmDelete = false)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void handleConfirmDeleteToken()}>Remove token</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .ta-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .ta-status-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
  }
  .ta-status-text {
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .ta-token-row {
    gap: 8px;
    align-items: center;
  }
  .ta-grow {
    flex: 1;
    min-width: 180px;
  }
  .ta-divider {
    border-top: 1px solid var(--border);
  }
  .ta-error {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--red);
    color: var(--red);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
</style>
