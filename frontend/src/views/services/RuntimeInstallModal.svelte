<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiDialog } from '../../components/ui';
  import type { ServiceStatus } from '../../lib/types';

  interface Props {
    service: ServiceStatus | null;
    installURL: string;
    installSHA: string;
    installPage: string;
    installBusy: boolean;
    installPhase?: 'resolve' | 'install' | '';
    urlValid: boolean;
    shaValid: boolean;
    onURLChange: (v: string) => void;
    onSHAChange: (v: string) => void;
    onResolveLatest: () => void;
    onInstall: () => void;
    onClose: () => void;
  }

  let {
    service,
    installURL,
    installSHA,
    installPage,
    installBusy,
    installPhase = '',
    urlValid,
    shaValid,
    onURLChange,
    onSHAChange,
    onResolveLatest,
    onInstall,
    onClose,
  }: Props = $props();
</script>

<UiDialog
  open={Boolean(service)}
  {onClose}
  ariaLabel={service ? `Install ${service.name}` : 'Install service'}
  level="modal"
  width="520px"
  padding="18px"
  initialFocus="input"
  dismissible={!installBusy}
>
  {#if service}
    <form
      class="inst-form"
      onsubmit={(e) => {
        e.preventDefault();
        if (!installBusy && urlValid && shaValid) onInstall();
      }}
    >
      <h3>Install {service.name}</h3>
      <p class="muted" style="margin:0;font-size:0.9286rem;">
        Downloads an HTTPS Windows .zip archive into your managed runtimes folder with zip-slip protection and required
        SHA-256 verification.
      </p>
      <div class="actions">
        <button class="btn btn-sm" type="button" disabled={installBusy} onclick={onResolveLatest}>
          {installPhase === 'resolve' ? 'Fetching…' : 'Fetch latest release'}
        </button>
        {#if installPage}
          <button class="btn btn-sm" type="button" onclick={() => coreApi.openURL(installPage)}>Official page</button>
        {/if}
      </div>
      <label class="dir-field">
        <span class="mono muted">HTTPS zip URL</span>
        <input
          type="text"
          placeholder="https://..."
          disabled={installBusy}
          value={installURL}
          oninput={(e) => onURLChange((e.currentTarget as HTMLInputElement).value)}
        />
      </label>
      <label class="dir-field">
        <span class="mono muted">Expected SHA-256 (required)</span>
        <input
          type="text"
          placeholder="64-char hex checksum"
          disabled={installBusy}
          value={installSHA}
          oninput={(e) => onSHAChange((e.currentTarget as HTMLInputElement).value)}
        />
      </label>
      {#if installURL.trim() && !urlValid}
        <div class="err-hint" role="alert">Enter a valid https:// archive URL.</div>
      {:else if installSHA.trim() && !shaValid}
        <div class="err-hint" role="alert">Enter a valid 64-character hex SHA-256 checksum to enable install.</div>
      {/if}
      <div class="actions" style="justify-content:flex-end;">
        <button class="btn" type="button" disabled={installBusy} onclick={onClose}>Cancel</button>
        <button class="btn btn-primary" type="submit" disabled={installBusy || !urlValid || !shaValid}>
          {installPhase === 'install' ? 'Installing…' : 'Download & extract'}
        </button>
      </div>
    </form>
  {/if}
</UiDialog>

<style>
  .inst-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .inst-form h3 {
    margin: 0;
    font-size: 1.1429rem;
  }
  .dir-field {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 0.8571rem;
  }
  .dir-field input {
    height: var(--input-h);
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
  }
  .err-hint {
    font-size: 0.8571rem;
    color: var(--red);
    margin-top: 2px;
  }
</style>
