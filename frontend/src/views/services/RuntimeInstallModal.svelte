<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';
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
  title={service ? `Install ${service.name}` : 'Install service'}
  description="Downloads and verifies a Windows archive using its SHA-256 checksum."
  level="modal"
  width="520px"
  padding="20px"
  initialFocus="input"
  dismissible={!installBusy}
>
  {#if service}
    <form
      class="stack"
      onsubmit={(e) => {
        e.preventDefault();
        if (!installBusy && urlValid && shaValid) onInstall();
      }}
    >
      <div class="row-wrap">
        <UiButton
          size="sm"
          icon="download"
          loading={installPhase === 'resolve'}
          disabled={installBusy}
          onclick={onResolveLatest}
        >
          {installPhase === 'resolve' ? 'Fetching…' : 'Fetch latest release'}
        </UiButton>
        {#if installPage}
          <UiButton size="sm" variant="ghost" icon="external" onclick={() => coreApi.openURL(installPage)}>
            Official page
          </UiButton>
        {/if}
      </div>
      <UiFormField
        label="HTTPS archive URL"
        forId="runtime-install-url"
        error={installURL.trim() && !urlValid ? 'Enter a valid https:// archive URL.' : undefined}
      >
        <input
          id="runtime-install-url"
          class="ui-input mono"
          type="text"
          placeholder="https://..."
          disabled={installBusy}
          value={installURL}
          oninput={(e) => onURLChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField
        label="Expected SHA-256"
        forId="runtime-install-sha"
        required
        error={installSHA.trim() && !shaValid
          ? 'Enter a valid 64-character hex SHA-256 checksum to enable install.'
          : undefined}
      >
        <input
          id="runtime-install-sha"
          class="ui-input mono"
          type="text"
          placeholder="64-char hex checksum"
          disabled={installBusy}
          value={installSHA}
          oninput={(e) => onSHAChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <div class="form-actions">
        <UiButton disabled={installBusy} onclick={onClose}>Cancel</UiButton>
        <UiButton
          variant="primary"
          type="submit"
          loading={installPhase === 'install'}
          disabled={installBusy || !urlValid || !shaValid}
        >
          {installPhase === 'install' ? 'Installing…' : 'Download & extract'}
        </UiButton>
      </div>
    </form>
  {/if}
</UiDialog>
