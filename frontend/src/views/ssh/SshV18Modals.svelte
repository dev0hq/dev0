<script lang="ts">
  import { Call } from '@wailsio/runtime';
  import { UiButton, UiCodeEditor, UiDialog, type CodeEditorLang } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { copyText } from '../../lib/ui';
  import { sshApi } from '../../modules/ssh/api';
  import type { GeneratedKeyInfo, MultiHostResult, SSHHost } from '../../lib/types';

  interface SSHConfigHostPreview {
    alias: string;
    hostName: string;
    user?: string;
    port: number;
    identityFile?: string;
    proxyJump?: string;
  }

  interface Props {
    hosts: SSHHost[];
    sftpEditOpen: boolean;
    sftpHost: SSHHost | null;
    sftpPath: string;
    sftpContent: string;
    sftpModTime: number;
    onCloseSftpEdit: () => void;
    onSftpSaved?: (content: string) => void;
    keygenOpen: boolean;
    onCloseKeygen: () => void;
    multiHostOpen: boolean;
    onCloseMultiHost: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    hosts,
    sftpEditOpen,
    sftpHost,
    sftpPath,
    sftpContent = $bindable(''),
    sftpModTime = $bindable(0),
    onCloseSftpEdit,
    onSftpSaved,
    keygenOpen,
    onCloseKeygen,
    multiHostOpen,
    onCloseMultiHost,
    onLog,
  }: Props = $props();

  let sftpBusy = $state(false);
  let sftpErr = $state('');
  let sftpConfirmProd = $state(false);

  let keyName = $state('id_ed25519_dev0');
  let keyComment = $state('');
  let keyPass = $state('');
  let keyBusy = $state(false);
  let keyErr = $state('');
  let generated = $state.raw<GeneratedKeyInfo | null>(null);

  let selectedHostIds = $state<string[]>([]);
  let multiCmd = $state('uptime');
  let multiConfirmProd = $state(false);
  let multiBusy = $state(false);
  let multiErr = $state('');
  let multiResults = $state.raw<MultiHostResult[]>([]);
  let cfgOpen = $state(false);
  let cfgBusy = $state(false);
  let cfgErr = $state('');
  let cfgHosts = $state.raw<SSHConfigHostPreview[]>([]);
  let cfgSelected = $state<string[]>([]);
  let prevSftpOpen = false;
  let prevSftpPath = '';
  let prevKeygenOpen = false;
  let prevMultiOpen = false;

  $effect(() => {
    if ((sftpEditOpen && !prevSftpOpen) || (sftpEditOpen && sftpPath !== prevSftpPath)) {
      sftpErr = '';
      sftpConfirmProd = false;
    }
    prevSftpOpen = sftpEditOpen;
    prevSftpPath = sftpPath;
  });

  $effect(() => {
    if (keygenOpen && !prevKeygenOpen) {
      keyErr = '';
    }
    prevKeygenOpen = keygenOpen;
  });

  $effect(() => {
    if (multiHostOpen && !prevMultiOpen) {
      multiErr = '';
      multiConfirmProd = false;
      const validIds = new Set(hosts.map((h) => h.id));
      selectedHostIds = selectedHostIds.filter((id) => validIds.has(id));
    }
    prevMultiOpen = multiHostOpen;
  });

  const sftpLang = $derived.by((): CodeEditorLang => {
    const low = sftpPath.toLowerCase();
    if (low.endsWith('.json')) return 'json';
    if (low.endsWith('.env') || low.includes('.env.')) return 'env';
    if (low.endsWith('.conf') || low.endsWith('.ini') || low.endsWith('.cfg')) return 'conf';
    return 'text';
  });

  const hasSelectedProd = $derived(selectedHostIds.some((id) => hosts.find((h) => h.id === id)?.env === 'production'));

  async function saveRemoteFile() {
    if (!sftpHost || !sftpPath) return;
    sftpBusy = true;
    sftpErr = '';
    try {
      const nextMtime = await sshApi.sftpWriteText(
        sftpHost.id,
        sftpPath,
        sftpContent,
        sftpModTime,
        sftpHost.env === 'production' ? sftpConfirmProd : false,
      );
      sftpModTime = nextMtime;
      sftpConfirmProd = false;
      onSftpSaved?.(sftpContent);
      onLog('sftp', 'ok', `Saved ${sftpPath}`);
    } catch (err) {
      sftpErr = String(err);
    } finally {
      sftpBusy = false;
    }
  }

  async function doGenerateKey() {
    keyBusy = true;
    keyErr = '';
    generated = null;
    try {
      generated = await sshApi.generateSSHKey(keyName.trim(), keyPass, keyComment.trim());
      keyPass = '';
      onLog('ssh', 'ok', `Generated Ed25519 key ${generated.name}`);
    } catch (err) {
      keyErr = String(err);
    } finally {
      keyBusy = false;
    }
  }

  function toggleHost(id: string) {
    if (selectedHostIds.includes(id)) {
      selectedHostIds = selectedHostIds.filter((x) => x !== id);
    } else {
      selectedHostIds = [...selectedHostIds, id];
    }
  }

  function toggleCfgHost(alias: string) {
    cfgSelected = cfgSelected.includes(alias) ? cfgSelected.filter((a) => a !== alias) : [...cfgSelected, alias];
  }

  async function scanSSHConfig() {
    cfgOpen = true;
    cfgErr = '';
    if (!isDesktop('SSHAPI')) {
      cfgErr = 'Reading ~/.ssh/config requires desktop runtime.';
      return;
    }
    cfgBusy = true;
    try {
      const list = (await Call.ByName('github.com/dev0hq/dev0/internal/app.SSHAPI.ListSSHConfigHosts')) as
        SSHConfigHostPreview[] | null;
      cfgHosts = list ?? [];
      const existing = new Set(hosts.map((h) => h.label.toLowerCase()));
      cfgSelected = cfgHosts.filter((h) => !existing.has(h.alias.toLowerCase())).map((h) => h.alias);
    } catch (err) {
      cfgErr = String(err);
    } finally {
      cfgBusy = false;
    }
  }

  async function importSelectedCfgHosts() {
    const picks = cfgHosts.filter((h) => cfgSelected.includes(h.alias));
    if (picks.length === 0) return;
    cfgBusy = true;
    cfgErr = '';
    let added = 0;
    try {
      for (const h of picks) {
        const draft: SSHHost = {
          id: '',
          label: h.alias,
          host: h.hostName || h.alias,
          port: h.port > 0 ? h.port : 22,
          username: h.user ?? '',
          authType: h.identityFile ? 'key' : 'agent',
          keyPath: h.identityFile ?? '',
          secretRef: '',
          jumpHostId: '',
          folder: '',
          env: 'staging',
        };
        await sshApi.saveSSHHost(draft, '');
        added++;
      }
      onLog('ssh', 'ok', `Imported ${added} host(s) from ~/.ssh/config`);
      cfgSelected = [];
    } catch (err) {
      cfgErr = String(err);
    } finally {
      cfgBusy = false;
    }
  }

  async function runMulti() {
    const validIds = new Set(hosts.map((h) => h.id));
    const targetIds = selectedHostIds.filter((id) => validIds.has(id));
    selectedHostIds = targetIds;
    if (targetIds.length === 0 || !multiCmd.trim()) return;
    multiBusy = true;
    multiErr = '';
    try {
      const results = await sshApi.runMultiHostSnippet(targetIds, multiCmd, hasSelectedProd ? multiConfirmProd : false);
      multiResults = results;
      const failed = results.filter((r) => r.error || r.exitCode !== 0).length;
      if (failed > 0) {
        onLog(
          'ssh',
          failed === results.length ? 'err' : 'warn',
          `Multi-host snippet finished: ${results.length - failed}/${results.length} succeeded (${failed} failed)`,
        );
      } else {
        onLog('ssh', 'ok', `Multi-host snippet completed on ${results.length} host(s)`);
      }
    } catch (err) {
      multiErr = String(err);
    } finally {
      multiBusy = false;
    }
  }
</script>

<UiDialog open={sftpEditOpen} onClose={onCloseSftpEdit} title="Edit {sftpPath}" width="760px">
  <div class="dlg-stack">
    <UiCodeEditor
      ariaLabel="Remote SFTP file editor"
      lang={sftpLang}
      minHeight="320px"
      maxHeight="60dvh"
      bind:value={sftpContent}
      onSave={saveRemoteFile}
    />
    {#if sftpHost?.env === 'production'}
      <label class="check-row">
        <input type="checkbox" bind:checked={sftpConfirmProd} />
        <span>Confirm writing to production host "{sftpHost.label}"</span>
      </label>
    {/if}
    {#if sftpErr}
      <div class="field-error" role="alert">{sftpErr}</div>
    {/if}
    <div class="dlg-actions">
      <UiButton size="sm" variant="ghost" onclick={onCloseSftpEdit}>Close</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={sftpBusy || (sftpHost?.env === 'production' && !sftpConfirmProd)}
        onclick={saveRemoteFile}
      >
        {sftpBusy ? 'Saving…' : 'Save (Ctrl+S)'}
      </UiButton>
    </div>
  </div>
</UiDialog>

<UiDialog open={keygenOpen} onClose={onCloseKeygen} title="Generate Ed25519 SSH Key" width="520px">
  <div class="dlg-stack">
    <input
      class="ui-input mono"
      type="text"
      aria-label="SSH key filename"
      placeholder="Key filename (e.g. id_ed25519_work)"
      bind:value={keyName}
    />
    <input
      class="ui-input"
      type="text"
      aria-label="SSH key comment (optional)"
      placeholder="Comment (optional, e.g. user@host)"
      bind:value={keyComment}
    />
    <input
      class="ui-input"
      type="password"
      aria-label="SSH key passphrase (optional)"
      placeholder="Passphrase (optional)"
      bind:value={keyPass}
    />
    {#if keyErr}
      <div class="field-error" role="alert">{keyErr}</div>
    {/if}
    {#if generated}
      <div class="gen-box mono">
        <div class="muted">Fingerprint: {generated.fingerprint}</div>
        <pre class="gen-pub">{generated.publicKey}</pre>
        <UiButton
          size="sm"
          icon="copy"
          onclick={async () => {
            const ok = await copyText(generated!.publicKey);
            onLog('ssh', ok ? 'ok' : 'warn', ok ? 'Copied public key' : 'Failed to copy public key');
          }}
        >
          Copy public key
        </UiButton>
      </div>
    {/if}
    <div class="dlg-actions">
      <UiButton size="sm" variant="ghost" onclick={onCloseKeygen}>Close</UiButton>
      <UiButton variant="primary" size="sm" disabled={keyBusy || !keyName.trim()} onclick={doGenerateKey}>
        {keyBusy ? 'Generating…' : 'Generate'}
      </UiButton>
    </div>
  </div>
</UiDialog>

<UiDialog open={multiHostOpen} onClose={onCloseMultiHost} title="Multi-Host Snippet Runner" width="680px">
  <div class="dlg-stack">
    <div class="host-picks">
      {#each hosts as h (h.id)}
        <label class="check-row">
          <input type="checkbox" checked={selectedHostIds.includes(h.id)} onchange={() => toggleHost(h.id)} />
          <span class="mono">{h.label}</span>
          {#if h.env === 'production'}
            <span class="badge red">prod</span>
          {/if}
        </label>
      {/each}
    </div>
    <input
      class="ui-input mono"
      type="text"
      aria-label="Command to run across selected hosts"
      placeholder="Command to run (e.g. uptime)"
      bind:value={multiCmd}
    />
    {#if hasSelectedProd}
      <label class="check-row">
        <input type="checkbox" bind:checked={multiConfirmProd} />
        <span>Confirm executing on selected production host(s)</span>
      </label>
    {/if}
    {#if multiErr}
      <div class="field-error" role="alert">{multiErr}</div>
    {/if}
    {#if multiResults.length > 0}
      <div class="mh-results">
        {#each multiResults as res (res.hostId)}
          <div class="mh-item">
            <div class="mh-head mono">
              <strong>{res.label}</strong>
              <span class="badge {res.error || res.exitCode !== 0 ? 'red' : 'ok'}">
                {res.error ? 'err' : `exit ${res.exitCode}`}
              </span>
              <span class="muted">{res.durationMs} ms</span>
            </div>
            <pre class="mh-out mono">{res.error || res.output || '(no output)'}</pre>
          </div>
        {/each}
      </div>
    {/if}
    <div class="dlg-actions">
      <UiButton size="sm" variant="ghost" onclick={onCloseMultiHost}>Close</UiButton>
      <UiButton size="sm" disabled={cfgBusy} onclick={scanSSHConfig}>Import ~/.ssh/config</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={multiBusy ||
          selectedHostIds.length === 0 ||
          !multiCmd.trim() ||
          (hasSelectedProd && !multiConfirmProd)}
        onclick={runMulti}
      >
        {multiBusy ? 'Running…' : 'Run across hosts'}
      </UiButton>
    </div>
    {#if cfgOpen}
      <div class="host-picks">
        {#if cfgErr}<div class="field-error" role="alert">{cfgErr}</div>{/if}
        {#if cfgHosts.length === 0 && !cfgBusy && !cfgErr}
          <span class="muted">No concrete hosts found in ~/.ssh/config.</span>
        {/if}
        {#each cfgHosts as ch (ch.alias)}
          <label class="check-row mono">
            <input type="checkbox" checked={cfgSelected.includes(ch.alias)} onchange={() => toggleCfgHost(ch.alias)} />
            <span>{ch.alias}</span>
            <span class="muted">{ch.user ? `${ch.user}@` : ''}{ch.hostName}:{ch.port}</span>
            {#if ch.proxyJump}<span class="badge">jump: {ch.proxyJump}</span>{/if}
          </label>
        {/each}
        {#if cfgHosts.length > 0}
          <div class="dlg-actions">
            <UiButton size="sm" variant="ghost" onclick={() => (cfgOpen = false)}>Hide</UiButton>
            <UiButton
              size="sm"
              variant="primary"
              disabled={cfgBusy || cfgSelected.length === 0}
              onclick={importSelectedCfgHosts}
            >
              Import selected ({cfgSelected.length})
            </UiButton>
          </div>
        {/if}
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .dlg-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .dlg-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  .gen-box {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 8px 10px;
    background: var(--bg-deep);
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .gen-pub {
    margin: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .host-picks {
    max-height: 150px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 6px 10px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .mh-results {
    max-height: 220px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .mh-item {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .mh-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .mh-out {
    margin: 0;
    padding: 6px 8px;
    font-size: 0.7857rem;
    white-space: pre-wrap;
    max-height: 120px;
    overflow: auto;
  }
</style>
