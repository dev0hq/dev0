<script lang="ts">
  import { UiFormField, UiSelect } from '../../components/ui';
  import type { Config } from '../../lib/types';
  import { WEB_SERVER_ITEMS } from './settingsHelpers';

  interface Props {
    draft: Config;
    dnsPortDraft: string;
    dnsPortError: string;
    proxyHttpPortDraft?: string;
    proxyHttpPortError?: string;
    proxyHttpsPortDraft?: string;
    proxyHttpsPortError?: string;
    onWebServerChange: (val: string) => void;
    onProxyHttpPortInput?: (val: string) => void;
    onProxyHttpsPortInput?: (val: string) => void;
    onTrafficCaptureChange: (enabled: boolean) => void;
    onDnsPortInput: (val: string) => void;
    onDnsEnabledChange: (enabled: boolean) => void;
  }

  let {
    draft,
    dnsPortDraft,
    dnsPortError,
    proxyHttpPortDraft = String(draft.proxy?.httpPort ?? 80),
    proxyHttpPortError = '',
    proxyHttpsPortDraft = String(draft.proxy?.httpsPort ?? 443),
    proxyHttpsPortError = '',
    onWebServerChange,
    onProxyHttpPortInput = () => {},
    onProxyHttpsPortInput = () => {},
    onTrafficCaptureChange,
    onDnsPortInput,
    onDnsEnabledChange,
  }: Props = $props();

  const draftWebServer = $derived((draft.proxy?.engine ?? draft.webServer ?? 'nginx').toLowerCase() || 'nginx');
  const draftTrafficCapture = $derived(Boolean(draft.proxy?.trafficCapture));
  const draftDnsEnabled = $derived(Boolean(draft.dnsEnabled));
  const webServerHint = $derived(
    draftWebServer === 'native'
      ? 'Pure-Go reverse proxy with dynamic SNI TLS 1.2+, HTTP/2, WebSocket/SSE, and PHP FastCGI — no external web server needed.'
      : 'Virtual host config format generated for local sites.',
  );
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Web server &amp; loopback DNS</h2>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField label="Web server" forId="settings-web-server" hint={webServerHint}>
        <UiSelect
          id="settings-web-server"
          items={WEB_SERVER_ITEMS}
          value={draftWebServer}
          fullWidth
          onValueChange={onWebServerChange}
        />
      </UiFormField>
      <UiFormField
        label="Loopback DNS port"
        forId="settings-dns-port"
        hint="Default 5353 requires no elevation. Port 53 requires elevated setup."
        error={dnsPortError || undefined}
      >
        <input
          id="settings-dns-port"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(dnsPortError)}
          value={dnsPortDraft}
          oninput={(e) => onDnsPortInput((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    </div>
    <div class="form-grid-2">
      <UiFormField
        label="Proxy HTTP port"
        forId="settings-proxy-http-port"
        hint="Default 80 (or 8080 when running without privileged port binding)."
        error={proxyHttpPortError || undefined}
      >
        <input
          id="settings-proxy-http-port"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(proxyHttpPortError)}
          value={proxyHttpPortDraft}
          oninput={(e) => onProxyHttpPortInput((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField
        label="Proxy HTTPS port"
        forId="settings-proxy-https-port"
        hint="Default 443 (or 8443 for non-privileged TLS listeners)."
        error={proxyHttpsPortError || undefined}
      >
        <input
          id="settings-proxy-https-port"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(proxyHttpsPortError)}
          value={proxyHttpsPortDraft}
          oninput={(e) => onProxyHttpsPortInput((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    </div>
    <div class="check-list">
      <label class="check-row">
        <span class="check-row-meta">
          <span class="check-row-title">Capture proxied HTTP traffic</span>
          <span class="check-row-desc">
            Records local request/response metadata into the HTTP Traffic Inspector when using the native proxy.
          </span>
        </span>
        <input
          type="checkbox"
          checked={draftTrafficCapture}
          onchange={(e) => onTrafficCaptureChange((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
      <label class="check-row">
        <span class="check-row-meta">
          <span class="check-row-title">Enable wildcard loopback DNS</span>
          <span class="check-row-desc">
            Responds with 127.0.0.1 / ::1 for *.{draft.tld || 'test'} and registered site aliases on 127.0.0.1.
          </span>
        </span>
        <input
          type="checkbox"
          checked={draftDnsEnabled}
          onchange={(e) => onDnsEnabledChange((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
    </div>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
</style>
