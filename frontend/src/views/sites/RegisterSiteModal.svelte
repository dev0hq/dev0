<script lang="ts">
  import { UiDialog, UiFormField, UiSelect } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { sitesApi } from '../../modules/sites/api';
  import { SITE_RUNTIME_OPTIONS } from './sitesViewHelpers';

  interface Props {
    open: boolean;
    tld: string;
    wwwRoot: string;
    onClose: () => void;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, tld, wwwRoot, onClose, onRefresh, onLog }: Props = $props();

  let regDomain = $state('');
  let regPath = $state('');
  let regRuntime = $state('php');
  let regPort = $state(0);
  let regTLS = $state(true);
  let regBusy = $state(false);

  async function submitRegisterSite() {
    const dom = regDomain.trim().toLowerCase();
    const p = regPath.trim();
    if (!dom || !p) return;
    regBusy = true;
    try {
      await sitesApi.registerSite({
        id: '',
        domain: dom,
        path: p,
        runtime: regRuntime,
        proxyPort: regRuntime === 'proxy' ? Number(regPort) || 3000 : 0,
        tlsEnabled: regTLS,
      });
      onLog('sites', 'ok', `Registered site ${dom}`);
      regDomain = '';
      regPath = '';
      regPort = 0;
      onClose();
      onRefresh();
    } catch (err) {
      onLog('sites', 'err', String(err));
    } finally {
      regBusy = false;
    }
  }
</script>

<UiDialog
  {open}
  onClose={() => {
    if (!regBusy) onClose();
  }}
  title="Register site"
  width="480px"
  dismissible={!regBusy}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitRegisterSite();
    }}
  >
    <UiFormField label="Domain" forId="reg-domain" required={true}>
      <input id="reg-domain" class="ui-input mono w-full" type="text" placeholder="app.{tld}" bind:value={regDomain} />
    </UiFormField>

    <UiFormField label="Folder path" forId="reg-path" required={true}>
      <div class="row-gap">
        <input
          id="reg-path"
          class="ui-input mono flex-1"
          type="text"
          placeholder="C:\Projects\my-app"
          bind:value={regPath}
        />
        <button
          class="btn btn-sm"
          type="button"
          onclick={async () => {
            try {
              const picked = await coreApi.pickDirectory('Select site folder', wwwRoot);
              if (picked) regPath = picked;
            } catch (err) {
              onLog('sites', 'err', String(err));
            }
          }}
        >
          Browse…
        </button>
      </div>
    </UiFormField>

    <div class="form-grid-2">
      <UiFormField label="Runtime" forId="reg-runtime">
        <UiSelect
          id="reg-runtime"
          items={SITE_RUNTIME_OPTIONS}
          value={regRuntime}
          fullWidth={true}
          mono={true}
          ariaLabel="Site runtime"
          onValueChange={(next) => (regRuntime = next)}
        />
      </UiFormField>

      {#if regRuntime === 'proxy'}
        <UiFormField label="Proxy port" forId="reg-port">
          <input id="reg-port" class="ui-input mono w-full" type="number" placeholder="3000" bind:value={regPort} />
        </UiFormField>
      {/if}
    </div>

    <label class="check-row reg-tls-row">
      <span class="check-row-title">Enable local HTTPS (TLS)</span>
      <input type="checkbox" bind:checked={regTLS} />
    </label>

    <div class="form-actions">
      <button class="btn" type="button" disabled={regBusy} onclick={onClose}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={regBusy || !regDomain.trim() || !regPath.trim()}>
        {regBusy ? 'Saving…' : 'Save site'}
      </button>
    </div>
  </form>
</UiDialog>

<style>
  .reg-tls-row {
    padding: 8px 0;
    cursor: pointer;
  }
</style>
